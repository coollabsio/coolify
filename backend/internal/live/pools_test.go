package live

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"app/internal/handoff"
	"github.com/redis/go-redis/v9"
)

func TestPoolsServeEachQueue(t *testing.T) {
	for _, cloud := range []bool{false, true} {
		pools, err := PoolsFromEnv(cloud)
		if err != nil {
			t.Fatal(err)
		}
		served := map[string]int{}
		for _, pool := range pools {
			for _, queue := range pool.Queues {
				served[queue]++
			}
		}
		for _, queue := range handoff.Queues {
			if served[queue] != 1 {
				t.Errorf("cloud=%v: %d pools serve %s", cloud, served[queue], queue)
			}
		}
		// A queue that only Horizon has would get no job in Go.
		if cloud && !slices.Equal(slices.Sorted(maps.Keys(queues.CloudPools)), slices.Sorted(slices.Values(handoff.Queues))) {
			t.Errorf("Horizon has the queues %v, and Go has %v", queues.CloudPools, handoff.Queues)
		}
	}
}

func TestPoolSizesComeFromTheEnvironment(t *testing.T) {
	slots := func(cloud bool) string {
		pools, err := PoolsFromEnv(cloud)
		if err != nil {
			return err.Error()
		}
		var out strings.Builder
		for _, pool := range pools {
			out.WriteString(pool.Name + "=" + strings.Repeat("|", pool.Slots) + " ")
		}
		return out.String()
	}
	t.Setenv("HORIZON_MAX_PROCESSES", "2") // The name in installations that had PHP.
	for _, name := range handoff.Queues {
		t.Setenv("HORIZON_"+strings.ToUpper(name)+"_PROCESSES", "1")
	}
	t.Setenv("WORKER_CRONS_PROCESSES", "3") // It wins.
	t.Setenv("HORIZON_SENTINEL_PROCESSES", "many")
	t.Setenv("WORKER_HIGH_PROCESSES", "")
	if got := slots(false); got != "default=|| " {
		t.Errorf("self-hosted: %s", got)
	}
	if got := slots(true); got != "high=| deployments=| crons=||| webhooks=| sentinel=|||||||||||||||||||| default=| maintenance=| " {
		t.Errorf("Cloud: %s", got)
	}
	for _, invalid := range []string{"0", "-1", "many", "1.5"} {
		t.Setenv("WORKER_CRONS_PROCESSES", invalid)
		if got := slots(true); got != "WORKER_CRONS_PROCESSES must be a positive number" {
			t.Errorf("%q: %s", invalid, got)
		}
	}
}

func TestQueueOfAJob(t *testing.T) {
	for _, c := range []struct {
		name, class, queue, args string
		selfHosted, cloud        string
	}{
		{"queue of the class", `App\Jobs\ApplicationDeploymentJob`, "", `{}`, "high", "deployments"},
		{"only Cloud has another queue", `App\Jobs\PushServerUpdateJob`, "", `{}`, "default", "sentinel"},
		{"queue of the caller", `App\Jobs\ApplicationDeploymentJob`, "crons", `{}`, "crons", "crons"},
		{"unknown queue of the caller", `App\Jobs\ApplicationDeploymentJob`, "slow", `{}`, "high", "deployments"},
		{"unknown class", `App\Jobs\NewJob`, "", `{}`, "default", "default"},
		{"argument of a task", `App\Jobs\CoolifyTask`, "", `{"queue":"deployments"}`, "deployments", "deployments"},
		{"task without the argument", `App\Jobs\CoolifyTask`, "", `{}`, "high", "high"},
		{"task with an unknown queue", `App\Jobs\CoolifyTask`, "", `{"queue":"slow"}`, "high", "high"},
		{"the argument of another job is not a queue", `App\Jobs\DockerCleanupJob`, "", `{"queue":"crons"}`, "high", "maintenance"},
	} {
		d := &delivery{Envelope: handoff.Envelope{Class: c.class, Queue: c.queue}, args: json.RawMessage(c.args)}
		for cloud, want := range map[bool]string{false: c.selfHosted, true: c.cloud} {
			if got := (&Worker{Deps: &Deps{Instance: Instance{Cloud: cloud}}}).queueOf(d); got != want {
				t.Errorf("%s, cloud=%v: %s, want %s", c.name, cloud, got, want)
			}
		}
	}
}

func (f fixture) pushTo(queue, name string) {
	f.t.Helper()
	if err := f.Queue.Push(f.t.Context(), handoff.Job{Class: `App\Jobs\` + name, Queue: queue}); err != nil {
		f.t.Fatal(err)
	}
}

// run starts the worker until the test ends.
func (f fixture) run() {
	ctx, stop := context.WithCancel(f.t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.Run(ctx)
	}()
	f.t.Cleanup(func() {
		stop()
		<-done
	})
}

func TestAFullPoolDoesNotDelayAnotherPool(t *testing.T) {
	f := start(t, "PoolLongJob", "PoolShortJob")
	f.Pools = []Pool{{Name: "maintenance", Queues: []string{"maintenance"}, Slots: 2}, {Name: "high", Queues: []string{"high"}, Slots: 1}}
	started, short, finish := make(chan bool, 5), make(chan bool, 1), make(chan struct{})
	define(t, "PoolLongJob", func(context.Context, *Deps, json.RawMessage) error {
		started <- true
		<-finish
		return nil
	}, Options{})
	define(t, "PoolShortJob", func(context.Context, *Deps, json.RawMessage) error { short <- true; return nil }, Options{})
	for range 5 {
		f.pushTo("maintenance", "PoolLongJob")
	}
	f.run()
	t.Cleanup(func() { close(finish) }) // Before the cleanup of run, which waits for the jobs.
	<-started
	<-started
	f.pushTo("high", "PoolShortJob")
	select {
	case <-short:
	case <-time.After(5 * time.Second):
		t.Fatal("the job of the free pool waits for the full pool")
	}
	if len(started) != 0 {
		t.Error("the full pool started more jobs than it has slots")
	}
}

func TestHighStartsBeforeDefaultInOnePool(t *testing.T) {
	f := start(t, "PoolFirstJob", "PoolOrderJob")
	f.Pools = []Pool{{Name: "default", Queues: handoff.Queues, Slots: 1}}
	busy, finish, order := make(chan bool), make(chan struct{}), make(chan string, 4)
	define(t, "PoolFirstJob", func(context.Context, *Deps, json.RawMessage) error {
		busy <- true
		<-finish
		return nil
	}, Options{})
	define(t, "PoolOrderJob", func(_ context.Context, _ *Deps, args json.RawMessage) error {
		var a struct{ Queue string }
		err := json.Unmarshal(args, &a)
		order <- a.Queue
		return err
	}, Options{})
	f.pushTo("high", "PoolFirstJob")
	f.run()
	<-busy
	// The only slot is taken, so all four wait.
	for _, queue := range []string{"default", "default", "high", "high"} {
		if err := f.Queue.Push(t.Context(), handoff.Job{Class: `App\Jobs\PoolOrderJob`, Queue: queue, Args: handoff.Args{"queue": queue}}); err != nil {
			t.Fatal(err)
		}
	}
	until(t, "the four jobs wait", func() bool {
		sizes, err := Status(t.Context(), f.Queue)
		waiting := int64(0)
		for _, queue := range sizes.Queues {
			if queue.Name != "inbox" {
				waiting += queue.Waiting
			}
		}
		return err == nil && waiting == 4
	})
	close(finish)
	got := []string{<-order, <-order, <-order, <-order}
	if want := []string{"high", "high", "default", "default"}; !slices.Equal(got, want) {
		t.Errorf("the jobs started in the order %v, want %v", got, want)
	}
}

func TestDatabaseConnections(t *testing.T) {
	for _, c := range []struct {
		cloud bool
		value string
		want  int
	}{{false, "", 16}, {true, "", 64}, {false, "30", 30}, {true, "2", 2}, {true, "1", 0}, {false, "x", 0}} {
		t.Setenv("WORKER_DB_CONNECTIONS", c.value)
		got, err := databaseConnections(c.cloud)
		if err == nil != (c.want > 0) || err == nil && got != c.want {
			t.Errorf("cloud=%v, %q: %d, %v", c.cloud, c.value, got, err)
		}
	}
	for _, limit := range []int{2, 3, 16, 64} {
		_, parts, err := openParts("postgres://localhost", limit)
		if err != nil {
			t.Fatal(err)
		}
		total := 0
		for _, part := range parts {
			n := part.Raw().Stats().MaxOpenConnections
			if n < 1 {
				t.Errorf("%d connections: a part has the limit %d", limit, n)
			}
			total += n
		}
		if total != limit {
			t.Errorf("the parts have %d connections, want %d", total, limit)
		}
	}
}

func TestEachSlotCanUseARedisConnection(t *testing.T) {
	pools, err := PoolsFromEnv(true)
	if err != nil {
		t.Fatal(err)
	}
	var o redis.Options
	sizeRedis(&o, pools)
	if o.PoolSize < 310+len(pools)+1 {
		t.Errorf("%d connections for 310 slots", o.PoolSize)
	}
	o = redis.Options{PoolSize: 5000}
	sizeRedis(&o, nil)
	if o.PoolSize != 5000 {
		t.Errorf("the pool size of the URL became %d", o.PoolSize)
	}
}

// Many jobs keep a transaction open, wait for something else, and also send single queries.
func TestOpenTransactionsDoNotBlockTheJobs(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, parts, err := openParts(dsn, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, part := range parts {
			part.Close()
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	const jobs = 40
	idle, release := make(chan struct{}, jobs), make(chan struct{})
	failed := make(chan error, jobs)
	for range jobs {
		go func() {
			failed <- func() error {
				tx, err := db.BeginTx(ctx, nil)
				if err != nil {
					return err
				}
				defer tx.Rollback()
				idle <- struct{}{}
				<-release // SSH, after a Commit started the next transaction.
				if _, err := tx.ExecContext(ctx, `SELECT 1`); err != nil {
					return err
				}
				if err := db.QueryRowContext(ctx, `SELECT 1 = ANY($1)`, []int64{1, 2}).Scan(new(bool)); err != nil {
					return err
				}
				return tx.Commit()
			}()
		}()
	}
	for range jobs {
		select {
		case <-idle:
		case <-ctx.Done():
			t.Fatal("a transaction without a statement holds a connection")
		}
	}
	if err := db.QueryRowContext(ctx, `SELECT 1`).Scan(new(int)); err != nil {
		t.Fatal(err)
	}
	close(release)
	for range jobs {
		if err := <-failed; err != nil {
			t.Fatal(err)
		}
	}
	open := 0
	for _, part := range parts {
		open += part.Raw().Stats().OpenConnections
		if closed := part.Raw().Stats().MaxIdleClosed; closed > 0 {
			t.Errorf("a part closed %d connections that the next job needs", closed)
		}
	}
	if open > 4 {
		t.Errorf("%d connections are open, the limit is 4", open)
	}
}
