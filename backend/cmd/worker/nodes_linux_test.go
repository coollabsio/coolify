package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

// These tests run several real worker processes on one Redis and one PostgreSQL: scripts/test-laravel-go-nodes.
//
// With COOLIFY_NODES_TEST_HOST this test binary is the worker: it adds two synthetic jobs and calls main(). Each process
// has its own UTS namespace, so that it can have its own host name.
func TestMain(m *testing.M) {
	host := os.Getenv("COOLIFY_NODES_TEST_HOST")
	if host == "" {
		os.Exit(m.Run())
	}
	if err := syscall.Sethostname([]byte(host)); err != nil {
		fmt.Fprintln(os.Stderr, "cannot set the host name of the test worker:", err)
		os.Exit(1)
	}
	live.Register("NodesOneTryJob", syntheticJob, live.Options{Tries: 1})
	live.Register("NodesTwoTriesJob", syntheticJob, live.Options{Tries: 2})
	main()
}

type synthetic struct{ ID, Wait, WaitAgain int } // Milliseconds of the first attempt and of the later ones.

func syntheticJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var job synthetic
	if err := json.Unmarshal(raw, &job); err != nil {
		return err
	}
	host, _ := os.Hostname()
	if _, err := d.DB.ExecContext(ctx, `INSERT INTO runs (job, host, attempt) VALUES ($1, $2, $3)`, job.ID, host, live.Attempt(ctx)); err != nil {
		return err
	}
	wait := job.Wait
	if live.Attempt(ctx) > 1 {
		wait = job.WaitAgain
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(wait) * time.Millisecond):
	}
	_, err := d.DB.ExecContext(ctx, `UPDATE runs SET done = true WHERE job = $1 AND attempt = $2`, job.ID, live.Attempt(ctx))
	return err
}

// cluster is one Coolify instance with its own database schema and Redis prefixes.
type cluster struct {
	t   *testing.T
	db  *sql.DB
	q   *handoff.Queue
	env []string
}

func newCluster(t *testing.T) *cluster {
	t.Helper()
	dsn, cache := os.Getenv("TEST_DATABASE_URL"), os.Getenv("TEST_REDIS_URL")
	if dsn == "" || cache == "" {
		t.Skip("run scripts/test-laravel-go-nodes")
	}
	t.Parallel()
	name := "nodes_" + strings.ToLower(rand.Text())
	address, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := address.Query()
	query.Set("search_path", name)
	address.RawQuery = query.Encode()
	db, err := sql.Open("pgx", address.String())
	if err != nil {
		t.Fatal(err)
	}
	options, err := redis.ParseURL(cache)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(options)
	t.Cleanup(func() {
		db.Exec(`DROP SCHEMA ` + name + ` CASCADE`)
		db.Close()
		client.Close()
	})
	if _, err := db.Exec(`CREATE SCHEMA ` + name + `;
		CREATE TABLE failed_jobs (id bigserial, uuid text, connection text, queue text, payload text, exception text, failed_at timestamp(0));
		CREATE TABLE runs (job int, host text, attempt int, done boolean NOT NULL DEFAULT false);
		CREATE TABLE instance_settings (id int, update_check_frequency text, auto_update_frequency text, is_auto_update_enabled boolean, instance_timezone text);
		INSERT INTO instance_settings VALUES (0, '0 0 1 1 *', '0 0 1 1 *', false, 'UTC')`); err != nil {
		t.Fatal(err)
	}
	secret := crypt.GenerateKey(crypt.AES256CBC)
	key, err := crypt.New(secret, crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	q, err := handoff.New(handoff.Config{Redis: client, Key: key, Prefix: name + ":", HorizonPrefix: name + ":horizon:", GoJobs: []string{"NodesOneTryJob", "NodesTwoTriesJob"}})
	if err != nil {
		t.Fatal(err)
	}
	return &cluster{t, db, q, append(os.Environ(),
		"APP_ENV=testing", "APP_KEY="+secret, "DATABASE_URL="+address.String(),
		"COOLIFY_QUEUE_URL="+cache, "COOLIFY_CACHE_URL="+cache, "REDIS_PREFIX="+name+":", "CACHE_PREFIX=cache:", "HORIZON_PREFIX="+name+":horizon:",
		"COOLIFY_VERSION=0.0.0", "COOLIFY_CLOUD=false", "COOLIFY_ROOT="+t.TempDir(), "COOLIFY_GO_WORKER=true", "COOLIFY_GO_WORKER_GRACE=5",
		"COOLIFY_GO_WORKER_CONCURRENCY=2", "COOLIFY_GO_JOBS=NodesOneTryJob,NodesTwoTriesJob", "COOLIFY_GO_SCHEDULER=false")}
}

type process struct {
	*exec.Cmd
	log   *bytes.Buffer
	ended chan error
}

// start starts a worker process on a node with this host name. env replaces variables of the cluster.
func (c *cluster) start(host string, args []string, env ...string) *process {
	c.t.Helper()
	p := &process{exec.Command(os.Args[0], args...), &bytes.Buffer{}, make(chan error, 1)}
	p.Env = append(append(append([]string{}, c.env...), "COOLIFY_NODES_TEST_HOST="+host), env...)
	p.Stdout, p.Stderr = p.log, p.log
	p.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUTS, Pdeathsig: syscall.SIGKILL}
	if os.Geteuid() != 0 {
		p.SysProcAttr.Cloneflags |= syscall.CLONE_NEWUSER
		p.SysProcAttr.UidMappings = []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}}
		p.SysProcAttr.GidMappings = []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}
	}
	if err := p.Start(); err != nil {
		c.t.Fatal(err)
	}
	go func() { p.ended <- p.Wait() }()
	c.t.Cleanup(func() {
		p.Process.Kill()
		select {
		case <-p.ended:
		case <-time.After(5 * time.Second):
		}
		if c.t.Failed() {
			c.t.Logf("log of %s:\n%s", host, p.log)
		}
	})
	return p
}

// stop ends the process and returns its error. A signal of zero waits for a process that ends itself.
func (c *cluster) stop(p *process, signal syscall.Signal) error {
	c.t.Helper()
	if signal != 0 {
		p.Process.Signal(signal)
	}
	select {
	case err := <-p.ended:
		p.ended <- err // For the cleanup.
		return err
	case <-time.After(20 * time.Second):
		c.t.Fatal("the process did not end")
		return nil
	}
}

func (c *cluster) push(class string, job synthetic) {
	c.t.Helper()
	args := handoff.Args{"ID": job.ID, "Wait": job.Wait, "WaitAgain": job.WaitAgain}
	queue := handoff.Queues[job.ID%len(handoff.Queues)]
	if err := c.q.Push(c.t.Context(), handoff.Job{Class: `App\Jobs\` + class, Args: args, Queue: queue}); err != nil {
		c.t.Fatal(err)
	}
}

func (c *cluster) count(query string, args ...any) (n int) {
	c.t.Helper()
	if err := c.db.QueryRowContext(c.t.Context(), query, args...).Scan(&n); err != nil {
		c.t.Fatal(err)
	}
	return n
}

// php returns the classes that wait for Horizon.
func (c *cluster) php() (classes []string) {
	c.t.Helper()
	jobs, err := c.q.Redis.LRange(c.t.Context(), c.q.Prefix+"queues:high", 0, -1).Result()
	if err != nil {
		c.t.Fatal(err)
	}
	for _, raw := range jobs {
		var job struct{ Data handoff.Envelope }
		if err := json.Unmarshal([]byte(raw), &job); err != nil {
			c.t.Fatal(err)
		}
		classes = append(classes, handoff.ShortName(job.Data.Class))
	}
	return classes
}

func (c *cluster) inGo() (n int64) {
	c.t.Helper()
	status, err := live.Status(c.t.Context(), c.q)
	if err != nil {
		c.t.Fatal(err)
	}
	for _, queue := range status.Queues {
		n += queue.Waiting + queue.Delayed + queue.Running
	}
	return n
}

// states returns the state of each node by host.
func (c *cluster) states() map[string]string {
	c.t.Helper()
	nodes, err := live.Nodes(c.t.Context(), c.q)
	if err != nil {
		c.t.Fatal(err)
	}
	states := map[string]string{}
	for _, node := range nodes {
		states[node.Host] = node.State
	}
	return states
}

func (c *cluster) until(what string, limit time.Duration, ok func() bool) {
	c.t.Helper()
	for deadline := time.Now().Add(limit); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			c.t.Fatalf("timeout: %s; %d jobs in Go, %d in PHP, %d started, nodes %v", what, c.inGo(), len(c.php()), c.count(`SELECT count(*) FROM runs`), c.states())
		}
	}
}

func (c *cluster) up(hosts ...string) {
	c.t.Helper()
	c.until("the nodes start", 30*time.Second, func() bool {
		states := c.states()
		for _, host := range hosts {
			if states[host] != live.StateRunning {
				return false
			}
		}
		return len(states) == len(hosts)
	})
}

func (c *cluster) pause(host string) {
	c.t.Helper()
	if err := live.Pause(c.t.Context(), c.q, host); err != nil {
		c.t.Fatal(err)
	}
	c.until(host+" pauses", 15*time.Second, func() bool { return c.states()[host] == live.StatePaused })
}

func TestNodesRunEachJobOnce(t *testing.T) {
	c := newCluster(t)
	one, two := c.start("one", nil), c.start("two", nil)
	c.up("one", "two")
	const jobs = 200
	for id := range jobs {
		c.push("NodesTwoTriesJob", synthetic{ID: id, Wait: 30})
	}
	c.until("all jobs end", 60*time.Second, func() bool { return c.inGo() == 0 })
	if runs, distinct := c.count(`SELECT count(*) FROM runs WHERE done`), c.count(`SELECT count(DISTINCT job) FROM runs`); runs != jobs || distinct != jobs {
		t.Errorf("%d runs of %d jobs instead of %d", runs, distinct, jobs)
	}
	for _, host := range []string{"one", "two"} {
		if n := c.count(`SELECT count(*) FROM runs WHERE host = $1`, host); n == 0 {
			t.Errorf("node %s ran no job", host)
		} else {
			t.Logf("node %s ran %d jobs", host, n)
		}
	}
	// A clean stop leaves nothing behind.
	if err := errors.Join(c.stop(one, syscall.SIGTERM), c.stop(two, syscall.SIGTERM)); err != nil || len(c.states()) != 0 {
		t.Error(err, c.states())
	}
}

func TestNodesTakeTheJobsOfAKilledNode(t *testing.T) {
	c := newCluster(t)
	c.start("healthy", nil)
	killed := c.start("killed", nil)
	c.up("healthy", "killed")
	c.pause("healthy")
	c.push("NodesOneTryJob", synthetic{ID: 1000, Wait: 600000})
	c.push("NodesTwoTriesJob", synthetic{ID: 1001, Wait: 600000})
	c.until("both slots are busy", 10*time.Second, func() bool { return c.count(`SELECT count(*) FROM runs WHERE host = 'killed'`) == 2 })
	for id := range 20 {
		c.push("NodesOneTryJob", synthetic{ID: id})
	}
	c.stop(killed, syscall.SIGKILL)
	if err := live.Continue(t.Context(), c.q, "healthy"); err != nil {
		t.Fatal(err)
	}
	c.until("the healthy node takes all jobs", 90*time.Second, func() bool { return c.inGo() == 0 })
	if n := c.count(`SELECT count(*) FROM runs WHERE job < 1000 AND host = 'healthy' AND done`); n != 20 || c.count(`SELECT count(*) FROM runs WHERE job < 1000`) != 20 {
		t.Errorf("%d of 20 waiting jobs ran once on the healthy node", n)
	}
	if n := c.count(`SELECT count(*) FROM runs WHERE job = 1000`); n != 1 {
		t.Errorf("the job with one try ran %d times", n)
	}
	if n := c.count(`SELECT count(*) FROM runs WHERE job = 1001 AND host = 'healthy' AND attempt = 2 AND done`); n != 1 {
		t.Errorf("the job with two tries ran again %d times", n)
	}
	if n := c.count(`SELECT count(*) FROM failed_jobs`); n != 1 || c.count(`SELECT count(*) FROM failed_jobs WHERE payload LIKE '%NodesOneTryJob%'`) != 1 {
		t.Errorf("%d failed jobs instead of the one with one try", n)
	}
	if states := c.states(); len(states) != 1 || states["healthy"] != live.StateRunning {
		t.Error(states)
	}
}

func TestNodesPauseAlone(t *testing.T) {
	c := newCluster(t)
	c.start("paused", nil)
	c.start("other", nil)
	c.up("paused", "other")
	c.pause("paused")
	for id := range 60 {
		c.push("NodesOneTryJob", synthetic{ID: id, Wait: 30})
	}
	c.until("the other node runs all jobs", 30*time.Second, func() bool { return c.inGo() == 0 })
	if n := c.count(`SELECT count(*) FROM runs WHERE host = 'other' AND done`); n != 60 || c.count(`SELECT count(*) FROM runs`) != 60 {
		t.Fatalf("the other node ran %d of 60 jobs", n)
	}
	if err := live.Continue(t.Context(), c.q, "paused"); err != nil {
		t.Fatal(err)
	}
	c.pause("other")
	c.push("NodesOneTryJob", synthetic{ID: 60})
	c.until("the continued node works again", 15*time.Second, func() bool { return c.count(`SELECT count(*) FROM runs WHERE host = 'paused' AND done`) == 1 })
}

func TestNodesScheduleAnEventOnce(t *testing.T) {
	c := newCluster(t)
	tick := func(minute string) {
		t.Helper()
		env := []string{"COOLIFY_GO_SCHEDULER=true", "COOLIFY_TEST_NOW=2026-03-04T05:" + minute + ":00Z"}
		one, two := c.start("one", []string{"-tick"}, env...), c.start("two", []string{"-tick"}, env...)
		if err := errors.Join(c.stop(one, 0), c.stop(two, 0)); err != nil {
			t.Fatal(err)
		}
	}
	started := func(class string) (n int) {
		for _, job := range c.php() {
			if job == class {
				n++
			}
		}
		return n
	}
	for i, minute := range []string{"07", "09"} {
		tick(minute)
		tick(minute) // A slow node that comes later.
		for _, class := range []string{"ServerManagerJob", "ReconcileGithubRunnersJob"} {
			if n := started(class); n != i+1 {
				t.Errorf("%s started %d times in %d minutes", class, n, i+1)
			}
		}
	}
}

func TestNodesHandBackOnlyWithoutAWorker(t *testing.T) {
	c := newCluster(t)
	worker := c.start("worker", nil)
	c.up("worker")
	// This takes about 15 seconds with two slots, which is longer than the hand-back waits without a worker.
	for id := range 60 {
		c.push("NodesOneTryJob", synthetic{ID: id, Wait: 500})
	}
	back := c.start("off", []string{"-hand-back"}, "COOLIFY_GO_WORKER=false", "COOLIFY_GO_JOBS=", "COOLIFY_CLOUD=true")
	c.until("the worker runs its jobs", 60*time.Second, func() bool { return c.inGo() == 0 })
	if n := c.count(`SELECT count(*) FROM runs WHERE done`); n != 60 || len(c.php()) != 0 {
		t.Fatalf("the worker ran %d of its 60 jobs, and PHP got %d", n, len(c.php()))
	}

	// The worker crashes with two running jobs. Its waiting jobs go to PHP, and so does the running one that can run again.
	c.push("NodesOneTryJob", synthetic{ID: 1000, Wait: 600000})
	c.push("NodesTwoTriesJob", synthetic{ID: 1001, Wait: 600000})
	c.until("both slots are busy", 10*time.Second, func() bool { return c.count(`SELECT count(*) FROM runs WHERE job >= 1000`) == 2 })
	for id := range 10 {
		c.push("NodesOneTryJob", synthetic{ID: 2000 + id})
	}
	if len(c.states()) != 1 {
		t.Error("the hand-back reports itself as a node", c.states())
	}
	c.stop(worker, syscall.SIGKILL)
	c.until("PHP gets all jobs", 90*time.Second, func() bool { return c.inGo() == 0 })
	waiting, running := 0, 0
	for _, class := range c.php() {
		if class == "NodesOneTryJob" {
			waiting++
		} else {
			running++
		}
	}
	if waiting != 10 || running != 1 || c.count(`SELECT count(*) FROM failed_jobs`) != 1 || c.count(`SELECT count(*) FROM runs WHERE job >= 1000`) != 2 {
		t.Errorf("PHP got %d of 10 waiting jobs and %d of 1 interrupted job, %d failed", waiting, running, c.count(`SELECT count(*) FROM failed_jobs`))
	}

	// On Coolify Cloud the process stays, for the next crash.
	select {
	case err := <-back.ended:
		t.Fatal("the hand-back ended", err)
	default:
	}
	if err := c.stop(back, syscall.SIGTERM); err != nil {
		t.Error(err)
	}
}
