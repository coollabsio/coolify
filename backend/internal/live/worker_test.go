package live

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"app/internal/database"
	"app/internal/handoff"
	"app/internal/nophp"
	"app/internal/sqltext"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
	"go.laravel.com/queue"
	"go.laravel.com/queue/redisqueue"
)

type fixture struct {
	*Worker
	t *testing.T
}

func start(t *testing.T, jobs ...string) fixture {
	t.Helper()
	dsn, url := os.Getenv("TEST_DATABASE_URL"), os.Getenv("TEST_REDIS_URL")
	if dsn == "" || url == "" {
		t.Skip("requires disposable PostgreSQL and Redis")
	}
	options, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	name := "live_" + strings.ToLower(rand.Text())
	db, err := database.Open(dsn, database.Options{Connections: 100, Settings: map[string]string{"search_path": name}})
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(options)
	t.Cleanup(func() {
		db.Exec(`DROP SCHEMA ` + sqltext.Name(name) + ` CASCADE`)
		db.Close()
		client.Close()
	})
	if _, err := db.Exec(`CREATE SCHEMA ` + sqltext.Name(name) + `; CREATE TABLE failed_jobs (id bigserial, uuid text UNIQUE, connection text, queue text, payload text, exception text, failed_at timestamp(0))`); err != nil {
		t.Fatal(err)
	}
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	q, err := handoff.New(handoff.Config{Redis: client, Key: key, Prefix: name + ":", HorizonPrefix: name + ":horizon:", GoJobs: jobs})
	if err != nil {
		t.Fatal(err)
	}
	return fixture{&Worker{Deps: &Deps{DB: db, Redis: client, CachePrefix: name + ":cache:", Queue: q, Key: key, Now: time.Now}, Pools: []Pool{{Name: "default", Queues: handoff.Queues, Slots: 2}}, Grace: 5 * time.Second,
		tick: 20 * time.Millisecond}, t}
}

func define(t *testing.T, name string, job Job, options Options) {
	Register(name, job, options)
	t.Cleanup(func() { delete(registry, name) })
}

func (f fixture) push(name string) {
	f.t.Helper()
	if err := f.Queue.Push(f.t.Context(), handoff.Job{Class: `App\Jobs\` + name, Args: handoff.Args{"id": 0}}); err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) drain() {
	f.t.Helper()
	if err := f.Drain(f.t.Context(), 0); err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) failures() (exceptions []string) {
	f.t.Helper()
	rows, err := f.DB.QueryContext(f.t.Context(), `SELECT exception FROM failed_jobs ORDER BY id`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			f.t.Fatal(err)
		}
		exceptions = append(exceptions, e)
	}
	return exceptions
}

func (f fixture) left() int {
	f.t.Helper()
	n := 0
	for _, name := range f.Queue.Names() {
		s, err := redisqueue.New(f.Queue.Redis, 0).Sizes(f.t.Context(), name)
		if err != nil {
			f.t.Fatal(err)
		}
		n += int(s.Pending + s.Delayed + s.Reserved)
	}
	return n
}

func (f fixture) phpQueue() int64 {
	f.t.Helper()
	n, err := f.Queue.Redis.LLen(f.t.Context(), f.Queue.Prefix+"queues:high").Result()
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestJobReceivesItsArgumentsOnce(t *testing.T) {
	f := start(t, "ExampleJob")
	var got []string
	define(t, "ExampleJob", func(_ context.Context, _ *Deps, args json.RawMessage) error {
		got = append(got, string(args))
		return nil
	}, Options{})
	f.push("ExampleJob")
	f.drain()
	if !slices.Equal(got, []string{`{"id":0}`}) || f.left() != 0 || f.phpQueue() != 0 || len(f.failures()) != 0 {
		t.Fatal(got, f.left(), f.phpQueue(), f.failures())
	}
}

func TestFailuresAreRetriedThenRecorded(t *testing.T) {
	f := start(t, "ExampleJob")
	runs, hooks := 0, 0
	define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error {
		runs++
		if runs == 2 {
			panic("second")
		}
		return errors.New("broken")
	}, Options{Tries: 3, Failed: func(_ context.Context, _ *Deps, _ json.RawMessage, cause error) error {
		if cause.Error() == "broken" {
			hooks++
		}
		return nil
	}})
	f.push("ExampleJob")
	f.drain()
	if got := f.failures(); runs != 3 || hooks != 1 || !slices.Equal(got, []string{"broken"}) || f.left() != 0 {
		t.Fatal(runs, hooks, got, f.left())
	}
	// The recorded payload is the handoff to PHP, so queue:retry runs the job there.
	var payload struct {
		Job  string
		Data handoff.Envelope
	}
	var raw string
	if err := f.DB.QueryRow(`SELECT payload FROM failed_jobs`).Scan(&raw); err != nil || json.Unmarshal([]byte(raw), &payload) != nil {
		t.Fatal(err)
	}
	if args, err := f.Queue.Open(payload.Data); err != nil || payload.Job != `App\Queue\GoHandoff@handle` || payload.Data.Class != `App\Jobs\ExampleJob` || payload.Data.Queue != "default" || string(args) != `{"id":0}` {
		t.Fatal(payload, err)
	}
}

func TestBackoffDelaysTheNextAttempt(t *testing.T) {
	f := start(t, "ExampleJob")
	runs := 0
	define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error { runs++; return errors.New("broken") }, Options{Tries: 3, Backoff: []time.Duration{time.Hour}})
	f.push("ExampleJob")
	f.drain()
	if runs != 1 || f.left() != 1 || len(f.failures()) != 0 {
		t.Fatal(runs, f.left(), f.failures())
	}
}

func TestExplicitFailureMissingModelAndExceptionLimit(t *testing.T) {
	for name, tc := range map[string]struct {
		err            error
		options        Options
		runs, failures int
	}{
		"fail":            {Fail(errors.New("final")), Options{Tries: 5}, 1, 1},
		"missing":         {ErrMissingModel, Options{Tries: 5}, 1, 1},
		"missing deleted": {ErrMissingModel, Options{Tries: 5, DeleteWhenMissingModels: true}, 1, 0},
		"max exceptions":  {errors.New("broken"), Options{RetryUntil: time.Hour, MaxExceptions: 2}, 2, 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := start(t, "ExampleJob")
			runs := 0
			define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error { runs++; return tc.err }, tc.options)
			f.push("ExampleJob")
			f.drain()
			if runs != tc.runs || len(f.failures()) != tc.failures || f.left() != 0 {
				t.Fatal(runs, f.failures(), f.left())
			}
		})
	}
}

// A killed worker leaves its lease behind. The job must not run a second time
// with one try, and must run again with two.
func TestCrashedWorker(t *testing.T) {
	for tries, want := range map[int]struct{ runs, failures int }{1: {0, 1}, 2: {1, 0}} {
		f := start(t, "ExampleJob")
		runs := 0
		Register("ExampleJob", func(context.Context, *Deps, json.RawMessage) error { runs++; return nil }, Options{Tries: tries})
		f.push("ExampleJob")
		driver := redisqueue.New(f.Queue.Redis, 0)
		inbox, err := driver.Reserve(t.Context(), []string{f.Queue.InboxName()})
		if err != nil {
			t.Fatal(err)
		}
		f.admit(t.Context(), driver, inbox)
		if job, err := driver.Reserve(t.Context(), []string{f.Queue.ReadyName("default")}); err != nil || job == nil {
			t.Fatal(job, err)
		}
		f.drain()
		if runs != 0 {
			t.Fatal("a leased job ran twice")
		}
		reserved := "queues:{" + f.Queue.ReadyName("default") + "}:reserved"
		id := f.Queue.Redis.ZRange(t.Context(), reserved, 0, 0).Val()[0]
		f.Queue.Redis.ZAdd(t.Context(), reserved, redis.Z{Score: 1, Member: id})
		f.drain()
		if runs != want.runs || len(f.failures()) != want.failures || f.left() != 0 {
			t.Fatal(tries, runs, f.failures(), f.left())
		}
		delete(registry, "ExampleJob")
	}
}

// The worker records a failure in PostgreSQL and then removes the job from Redis. Without the second step the job
// comes back, although its attempts are not used up.
func TestAFailureThatStaysInRedisIsRecordedOnce(t *testing.T) {
	f := start(t, "ExampleJob")
	runs, hooks := 0, 0
	define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error { runs++; return Fail(errors.New("broken")) }, Options{
		Tries: 3,
		Failed: func(context.Context, *Deps, json.RawMessage, error) error {
			hooks++
			return nil
		},
	})
	f.push("ExampleJob")
	driver := redisqueue.New(f.Queue.Redis, 0)
	inbox, err := driver.Reserve(t.Context(), []string{f.Queue.InboxName()})
	if err != nil {
		t.Fatal(err)
	}
	f.admit(t.Context(), driver, inbox)
	job, err := driver.Reserve(t.Context(), []string{f.Queue.ReadyName("default")})
	if err != nil || job == nil {
		t.Fatal(job, err)
	}
	f.process(t.Context(), driver, undeletable{job})
	if runs != 1 || hooks != 1 || len(f.failures()) != 1 || f.left() != 1 {
		t.Fatal(runs, hooks, f.failures(), f.left())
	}
	reserved := "queues:{" + f.Queue.ReadyName("default") + "}:reserved"
	id := f.Queue.Redis.ZRange(t.Context(), reserved, 0, 0).Val()[0]
	f.Queue.Redis.ZAdd(t.Context(), reserved, redis.Z{Score: 1, Member: id})
	f.drain()
	if runs != 1 || hooks != 1 || len(f.failures()) != 1 || f.left() != 0 {
		t.Fatal(runs, hooks, f.failures(), f.left())
	}
}

// undeletable is a job whose connection to Redis breaks before the worker removes it.
type undeletable struct{ queue.Reserved }

func (undeletable) Delete(context.Context) (bool, error) {
	return false, errors.New("connection reset")
}

// A worker can stop between the two steps of an admission, and the next one admits the job again.
func TestJobAdmittedTwiceRunsOnce(t *testing.T) {
	for name, options := range map[string]Options{"plain": {Tries: 2}, "unique": {Tries: 2, Unique: &Unique{For: time.Minute}}} {
		t.Run(name, func(t *testing.T) {
			f := start(t, "ExampleJob")
			runs := 0
			define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error {
				if runs++; runs == 1 {
					return errors.New("the second attempt must still run")
				}
				return nil
			}, options)
			f.push("ExampleJob")
			driver := redisqueue.New(f.Queue.Redis, 0)
			first, err := driver.Reserve(t.Context(), []string{f.Queue.InboxName()})
			if err != nil || first == nil {
				t.Fatal(first, err)
			}
			reserved := "queues:{" + f.Queue.InboxName() + "}:reserved"
			f.Queue.Redis.ZAdd(t.Context(), reserved, redis.Z{Score: 1, Member: f.Queue.Redis.ZRange(t.Context(), reserved, 0, 0).Val()[0]})
			second, err := driver.Reserve(t.Context(), []string{f.Queue.InboxName()})
			if err != nil || second == nil {
				t.Fatal(second, err)
			}
			f.admit(t.Context(), driver, first) // It no longer holds the lease, so the job stays in the inbox.
			f.admit(t.Context(), driver, second)
			f.drain()
			if runs != 2 || f.left() != 0 || len(f.failures()) != 0 {
				t.Fatalf("%d runs instead of a failed one and its retry, %d jobs left, failures %v", runs, f.left(), f.failures())
			}
		})
	}
}

// A panic in a hook must not end the process, because every restart would meet the same job.
func TestPanicInAHookFailsOnlyTheJob(t *testing.T) {
	job := func(context.Context, *Deps, json.RawMessage) error { return errors.New("the job failed") }
	for name, options := range map[string]Options{
		"unique id": {Unique: &Unique{For: time.Minute, ID: func(context.Context, *Deps, json.RawMessage) (string, error) { panic("hook") }}},
		"limits":    {Limits: func(context.Context, *Deps, json.RawMessage) (time.Duration, time.Duration, error) { panic("hook") }},
		"failed":    {Failed: func(context.Context, *Deps, json.RawMessage, error) error { panic("hook") }},
	} {
		t.Run(name, func(t *testing.T) {
			f := start(t, "ExampleJob")
			define(t, "ExampleJob", job, options)
			f.push("ExampleJob")
			f.drain()
			want := "panic: hook"
			if name == "failed" {
				want = "the job failed"
			}
			if got := f.failures(); len(got) != 1 || got[0] != want || f.left() != 0 {
				t.Fatalf("failures %q instead of %q, %d jobs left", got, want, f.left())
			}
		})
	}
}

func TestUniqueLockIsSharedWithLaravel(t *testing.T) {
	f := start(t, "ExampleJob")
	runs := 0
	key := f.CachePrefix + `laravel_unique_job:App\Jobs\ExampleJob:seven`
	define(t, "ExampleJob", func(ctx context.Context, d *Deps, _ json.RawMessage) error {
		runs++
		if f.Queue.Redis.TTL(ctx, key).Val() <= 0 {
			t.Error("the lock is not held while the job runs")
		}
		return nil
	}, Options{Unique: &Unique{For: time.Minute, ID: func(context.Context, *Deps, json.RawMessage) (string, error) { return "seven", nil }}})

	f.Queue.Redis.Set(t.Context(), key, "php", time.Minute)
	f.push("ExampleJob")
	f.drain()
	if runs != 0 || f.left() != 0 || f.Queue.Redis.Get(t.Context(), key).Val() != "php" {
		t.Fatal("Go ran a job that PHP has queued, or took its lock")
	}
	f.Queue.Redis.Del(t.Context(), key)
	f.push("ExampleJob")
	f.push("ExampleJob")
	f.drain()
	if runs != 1 || f.Queue.Redis.Exists(t.Context(), key).Val() != 0 {
		t.Fatal(runs)
	}
}

func TestOverlapDropsOrReleases(t *testing.T) {
	for _, release := range []bool{false, true} {
		f := start(t, "ExampleJob")
		runs := 0
		Register("ExampleJob", func(context.Context, *Deps, json.RawMessage) error { runs++; return nil }, Options{Overlap: &Overlap{
			Key:         func(context.Context, *Deps, json.RawMessage) (string, error) { return "server", nil },
			ExpireAfter: time.Minute, Release: release, ReleaseAfter: time.Hour,
		}})
		key := f.CachePrefix + `laravel-queue-overlap:App\Jobs\ExampleJob:server`
		f.Queue.Redis.Set(t.Context(), key, "php", time.Minute)
		f.push("ExampleJob")
		f.drain()
		left := 0
		if release {
			left = 1
		}
		if runs != 0 || f.left() != left || len(f.failures()) != 0 {
			t.Fatal(release, runs, f.left())
		}
		f.Queue.Redis.Del(t.Context(), key)
		f.push("ExampleJob")
		f.drain()
		if runs != 1 || f.Queue.Redis.Exists(t.Context(), key).Val() != 0 {
			t.Fatal("the lock blocks a later job", runs)
		}
		delete(registry, "ExampleJob")
	}
}

func TestOnlySelectedJobsWithAHandlerRunInGo(t *testing.T) {
	f := start(t, "MissingJob")
	define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error { t.Error("ran"); return nil }, Options{})
	f.push("ExampleJob") // Not in COOLIFY_GO_JOBS.
	if f.phpQueue() != 1 || f.left() != 0 {
		t.Fatal("an unselected job must go to PHP")
	}
	f.push("MissingJob") // Selected, but this worker does not know it.
	f.drain()
	if f.phpQueue() != 2 || f.left() != 0 {
		t.Fatal(f.phpQueue(), f.left())
	}
}

func TestActionRunsUnderItsOwnClass(t *testing.T) {
	f := start(t, "StopThing")
	ran := 0
	RegisterAction(`Database\StopThing`, func(context.Context, *Deps, json.RawMessage) error { ran++; return nil })
	t.Cleanup(func() { delete(registry, "StopThing") })
	if Handles(`App\Jobs\StopThing`) || !Handles(`App\Actions\Database\StopThing`) {
		t.Fatal("an action has its own class")
	}
	if err := f.Queue.Push(t.Context(), handoff.Job{Class: `App\Actions\Database\StopThing`}); err != nil {
		t.Fatal(err)
	}
	f.drain()
	if ran != 1 || f.phpQueue() != 0 || f.left() != 0 || len(f.failures()) != 0 {
		t.Fatal(ran, f.phpQueue(), f.left(), f.failures())
	}
}

func TestWithoutPHPAJobWithoutHandlerFails(t *testing.T) {
	t.Setenv("COOLIFY_GO_ONLY", "true")
	f := start(t, "")
	before := nophp.Count()
	f.push("MissingJob")
	f.drain()
	if nophp.Count() != before+1 || f.phpQueue() != 0 || f.left() != 0 || len(f.failures()) != 1 {
		t.Fatal(nophp.Count()-before, f.phpQueue(), f.left(), f.failures())
	}
}

func TestArgumentsSetTheTimeoutAndTheLock(t *testing.T) {
	f := start(t, "ExampleJob")
	id, dropped := "", 0
	define(t, "ExampleJob", func(ctx context.Context, d *Deps, _ json.RawMessage) error {
		id = ID(ctx)
		if ttl := d.Queue.Redis.TTL(ctx, d.CachePrefix+`laravel-queue-overlap:App\Jobs\ExampleJob:7`).Val(); ttl <= 50*time.Second || ttl > time.Minute {
			t.Error("lock time", ttl)
		}
		<-ctx.Done()
		return ctx.Err()
	}, Options{
		Limits: func(context.Context, *Deps, json.RawMessage) (time.Duration, time.Duration, error) {
			return 100 * time.Millisecond, time.Minute, nil
		},
		Overlap: &Overlap{Key: func(context.Context, *Deps, json.RawMessage) (string, error) { return "7", nil }, Dropped: func(context.Context, *Deps, json.RawMessage) error {
			dropped++
			return nil
		}},
		Failed: func(ctx context.Context, _ *Deps, _ json.RawMessage, _ error) error {
			if id == "" || ID(ctx) != id || Attempt(ctx) != 1 {
				t.Error("the failed hook belongs to another run", id, ID(ctx), Attempt(ctx))
			}
			return nil
		},
	})
	f.push("ExampleJob")
	f.drain()
	if got := f.failures(); len(got) != 1 || dropped != 0 {
		t.Fatal(got, dropped)
	}
	f.Queue.Redis.Set(t.Context(), f.CachePrefix+`laravel-queue-overlap:App\Jobs\ExampleJob:7`, "other", time.Minute)
	f.push("ExampleJob")
	f.drain()
	if len(f.failures()) != 1 || dropped != 1 || f.left() != 0 {
		t.Fatal(f.failures(), dropped, f.left())
	}
}

func TestShutdownWaitsForRunningJobs(t *testing.T) {
	for name, tc := range map[string]struct {
		grace    time.Duration
		failures int
	}{"finishes": {5 * time.Second, 0}, "grace ends": {50 * time.Millisecond, 1}} {
		t.Run(name, func(t *testing.T) {
			f := start(t, "ExampleJob")
			f.Grace = tc.grace
			var running, highest, finished atomic.Int32
			begun := make(chan struct{}, 9)
			define(t, "ExampleJob", func(ctx context.Context, _ *Deps, _ json.RawMessage) error {
				highest.Store(max(highest.Load(), running.Add(1)))
				defer running.Add(-1)
				begun <- struct{}{}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(400 * time.Millisecond):
					finished.Add(1)
					return nil
				}
			}, Options{})
			f.Pools[0].Slots = 1
			f.push("ExampleJob")
			f.push("ExampleJob")
			ctx, stop := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() { f.Run(ctx); close(done) }()
			<-begun
			stop()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the worker did not stop")
			}
			failures := f.failures()
			if highest.Load() != 1 || int(finished.Load()) != 1-tc.failures || len(failures) != tc.failures || f.left() != 1 {
				t.Fatal(highest.Load(), finished.Load(), failures, f.left())
			}
			if tc.failures == 1 && !strings.Contains(failures[0], errShutdown.Error()) {
				t.Fatal(failures)
			}
		})
	}
}

// The state of an operator command: the job has no limit, the node reports that it stops, and no other job starts.
func TestFinishWaitsForALongJobAndReportsIt(t *testing.T) {
	f := start(t, "ExampleJob")
	f.Grace, f.Pools[0].Slots = 50*time.Millisecond, 1
	var clock atomic.Int64
	clock.Store(time.Now().Unix())
	f.Now = func() time.Time { return time.Unix(clock.Load(), 0) }
	finish := make(chan struct{})
	f.Finish = finish
	begun, end := make(chan struct{}, 9), make(chan struct{})
	define(t, "ExampleJob", func(ctx context.Context, _ *Deps, _ json.RawMessage) error {
		begun <- struct{}{}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-end:
			return nil
		}
	}, Options{})
	f.push("ExampleJob")
	f.push("ExampleJob")
	done := make(chan struct{})
	go func() { f.Run(t.Context()); close(done) }()
	<-begun
	close(finish)
	until(t, "the node reports that it stops", func() bool { n := f.nodes(); return len(n) == 1 && n[0].State == StateStopping })
	seen := f.nodes()[0].SeenAt
	clock.Store(seen + 1)
	until(t, "the reports continue", func() bool { return f.nodes()[0].SeenAt == seen+1 })
	if n := f.nodes()[0]; len(n.Jobs) != 1 {
		t.Fatalf("%+v", n)
	}
	select {
	case <-done:
		t.Fatal("the worker did not wait for its job")
	default:
	}
	close(end)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not stop after its last job")
	}
	if got := f.failures(); len(got) != 0 || f.left() != 1 || len(f.nodes()) != 0 || len(begun) != 0 {
		t.Fatal(got, f.left(), f.nodes(), len(begun))
	}
}

// "docker stop" can come while the worker waits for a long job. The limit then ends the job, and its result is stored once.
func TestShutdownLimitsAJobThatFinishWaitsFor(t *testing.T) {
	f := start(t, "ExampleJob")
	f.Grace = 50 * time.Millisecond
	finish := make(chan struct{})
	f.Finish = finish
	begun, hooks := make(chan struct{}, 9), 0
	define(t, "ExampleJob", func(ctx context.Context, _ *Deps, _ json.RawMessage) error {
		begun <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}, Options{Failed: func(context.Context, *Deps, json.RawMessage, error) error { hooks++; return nil }})
	f.push("ExampleJob")
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { f.Run(ctx); close(done) }()
	<-begun
	close(finish)
	until(t, "the node reports that it stops", func() bool { n := f.nodes(); return len(n) == 1 && n[0].State == StateStopping })
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the limit did not end the job")
	}
	if got := f.failures(); len(got) != 1 || !strings.Contains(got[0], errShutdown.Error()) || hooks != 1 || f.left() != 0 || len(begun) != 0 {
		t.Fatal(got, hooks, f.left(), len(begun))
	}
}

func TestTimeoutEndsTheJob(t *testing.T) {
	f := start(t, "ExampleJob")
	define(t, "ExampleJob", func(ctx context.Context, _ *Deps, _ json.RawMessage) error { <-ctx.Done(); return ctx.Err() }, Options{Timeout: 20 * time.Millisecond})
	f.push("ExampleJob")
	f.drain()
	if got := f.failures(); len(got) != 1 || !strings.HasPrefix(got[0], `App\Jobs\ExampleJob has timed out`) {
		t.Fatal(got)
	}
}

func TestFailedJobStoresRedactedException(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "jobs.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE failed_jobs (uuid text UNIQUE, connection text, queue text, payload text, exception text, failed_at timestamp)"); err != nil {
		t.Fatal(err)
	}
	q := &handoff.Queue{Config: handoff.Config{Now: time.Now}}
	w := Worker{Deps: &Deps{DB: db, Queue: q, Now: time.Now}}
	d := delivery{Envelope: handoff.Envelope{ID: "test-job"}, Reserved: undeletable{}}
	w.fail(t.Context(), &d, errors.New("request failed\nAuthorization: Bearer synthetic\nretry later"))
	var got string
	if err := db.QueryRow("SELECT exception FROM failed_jobs").Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "request failed\nAuthorization: <REDACTED>\nretry later" {
		t.Errorf("exception = %q", got)
	}
}
