package live

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"app/internal/handoff"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/queue"
)

// until fails the test when ok does not become true in ten seconds.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timeout: " + what)
		}
	}
}

func (f fixture) nodes() []Node {
	f.t.Helper()
	nodes, err := Nodes(f.t.Context(), f.Queue)
	if err != nil {
		f.t.Fatal(err)
	}
	return nodes
}

func TestNodeIsVisibleWhileItWorksAndPausesWithoutLosingItsJob(t *testing.T) {
	f := start(t, "all")
	started, finish := make(chan struct{}, 2), make(chan struct{})
	define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error {
		started <- struct{}{}
		<-finish
		return nil
	}, Options{})
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { f.Run(ctx); close(ended) }()
	f.push("ExampleJob")
	<-started
	f.report(ctx)
	nodes := f.nodes()
	if len(nodes) != 1 || nodes[0].State != StateRunning || nodes[0].Pools[0].Busy != 1 || len(nodes[0].Jobs) != 1 || nodes[0].Jobs[0].Class != `App\Jobs\ExampleJob` {
		t.Fatalf("%+v", nodes)
	}
	if err := Pause(ctx, f.Queue, nodes[0].Host); err != nil {
		t.Fatal(err)
	}
	f.report(ctx)
	f.report(ctx)
	if nodes = f.nodes(); nodes[0].State != StatePaused {
		t.Fatalf("%+v", nodes)
	}
	close(finish)
	until(t, "the running job ends", func() bool { f.report(ctx); return len(f.nodes()[0].Jobs) == 0 })
	time.Sleep(1200 * time.Millisecond) // A Reserve that started before the pause waits one second.
	f.push("ExampleJob")
	select {
	case <-started:
		t.Fatal("a paused node started a job")
	case <-time.After(1500 * time.Millisecond):
	}
	if err := Continue(ctx, f.Queue, nodes[0].Host); err != nil {
		t.Fatal(err)
	}
	f.report(ctx)
	<-started
	stop()
	<-ended
	if nodes := f.nodes(); len(nodes) != 0 || f.left() != 0 {
		t.Fatalf("%+v %d", nodes, f.left())
	}
}

// A node whose clock is two minutes ahead must not remove the other nodes from the list, and a crashed one must go.
func TestNodesWithDifferentClocksSeeEachOther(t *testing.T) {
	f := start(t)
	ahead := *f.Deps
	ahead.Now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	for _, w := range []*Worker{{Deps: f.Deps, id: "crashed"}, {Deps: f.Deps, id: "on-time"}, {Deps: &ahead, id: "ahead"}} {
		w.report(t.Context())
	}
	if nodes := f.nodes(); len(nodes) != 3 {
		t.Fatalf("%+v", nodes)
	}
	f.Queue.Redis.Del(t.Context(), nodeKey(f.Queue, "crashed")) // As after 45 seconds.
	(&Worker{Deps: f.Deps, id: "on-time"}).report(t.Context())
	if ids := f.Queue.Redis.ZRange(t.Context(), nodesKey(f.Queue), 0, -1).Val(); len(ids) != 2 || len(f.nodes()) != 2 {
		t.Fatal(ids, f.nodes())
	}
}

// Without Redis a node continues its job and stays paused, and it is visible again after the break.
func TestNodeSurvivesABreakOfRedis(t *testing.T) {
	f := start(t)
	w := &Worker{Deps: f.Deps, id: "node", host: "node"}
	if err := Pause(t.Context(), f.Queue, "node"); err != nil {
		t.Fatal(err)
	}
	w.report(t.Context())
	good := f.Queue.Redis
	broken := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	defer broken.Close()
	f.Queue.Redis = broken
	w.report(t.Context())
	f.Queue.Redis = good
	if !w.paused.Load() {
		t.Fatal("the break ended the pause")
	}
	f.Queue.Redis.Del(t.Context(), nodeKey(f.Queue, "node"), nodesKey(f.Queue)) // The break was longer than 45 seconds.
	w.report(t.Context())
	if nodes := f.nodes(); len(nodes) != 1 || nodes[0].State != StatePaused {
		t.Fatalf("%+v", nodes)
	}
}

type attempt struct {
	queue.Reserved
	n int
}

func (a attempt) Attempts() int { return a.n }

// After a break the same process can get the job again while its first attempt still ends.
func TestTwoAttemptsOfOneJobAreListedApart(t *testing.T) {
	f := start(t)
	d := func(n int) *delivery {
		return &delivery{Envelope: handoff.Envelope{ID: "job", Class: `App\Jobs\ExampleJob`}, Reserved: attempt{n: n}}
	}
	first, second := f.track(d(1)), f.track(d(2))
	first()
	if n := f.node(); len(n.Jobs) != 1 || n.Jobs[0].Attempt != 2 || n.Pools[0].Busy != 1 {
		t.Fatalf("%+v", n)
	}
	second()
	if n := f.node(); len(n.Jobs) != 0 {
		t.Fatalf("%+v", n)
	}
}

// After a time with the PHP image, the Go queues can hold jobs that nobody wants any more.
func TestAJobFromBeforeATimeWithoutGoWorkersFails(t *testing.T) {
	for name, test := range map[string]struct {
		since time.Duration // How long the Go workers run already. Zero is the first worker after a time without any.
		age   time.Duration
		ran   bool
	}{
		"old job, first worker":          {0, 2 * time.Hour, false},
		"new job, first worker":          {0, 0, true},
		"after a short stop":             {0, 50 * time.Minute, true},
		"old job, workers never stopped": {3 * time.Hour, 2 * time.Hour, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := start(t, "all")
			ran := make(chan struct{}, 1)
			define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error { ran <- struct{}{}; return nil }, Options{})
			if test.since > 0 {
				f.Queue.Redis.Set(t.Context(), f.Queue.Prefix+"go-workers:since", time.Now().Add(-test.since).Unix(), time.Minute)
			}
			f.Queue.Now = func() time.Time { return time.Now().Add(-test.age) }
			f.push("ExampleJob")
			ctx, stop := context.WithCancel(t.Context())
			ended := make(chan struct{})
			go func() { defer close(ended); f.Run(ctx) }()
			until(t, "the job is settled", func() bool { return f.left() == 0 })
			if ttl := f.Queue.Redis.TTL(t.Context(), f.Queue.Prefix+"go-workers:since").Val(); ttl < 50*time.Minute {
				t.Errorf("the start of the workers is forgotten in %s", ttl)
			}
			stop()
			<-ended
			if (len(ran) == 1) != test.ran || (len(f.failures()) == 0) != test.ran {
				t.Errorf("ran %d times, failures %q", len(ran), f.failures())
			}
		})
	}
}

func TestSlotsChangeWhileJobsRun(t *testing.T) {
	f := start(t, "all")
	started, finish := make(chan struct{}, 10), make(chan struct{})
	define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error {
		started <- struct{}{}
		<-finish
		return nil
	}, Options{})
	run := func() (stop func()) {
		ctx, cancel := context.WithCancel(t.Context())
		ended := make(chan struct{})
		go func() { defer close(ended); f.Run(ctx) }()
		until(t, "the node reports", func() bool { return len(f.nodes()) == 1 })
		return func() { cancel(); <-ended }
	}
	save := func(n *int) {
		t.Helper()
		if err := SetSlots(t.Context(), f.Queue, false, f.nodes()[0].Host, "default", n); err != nil {
			t.Fatal(err)
		}
	}
	size := func(n int) func() bool {
		return func() bool { p := f.nodes()[0].Pools[0]; return p.Slots == n && p.DefaultSlots == 2 }
	}
	running := func(n int) {
		t.Helper()
		until(t, "the jobs start", func() bool { return len(started) == n })
		time.Sleep(1500 * time.Millisecond) // One more job would start in this time.
		if len(started) != n {
			t.Fatalf("%d jobs started, want %d", len(started), n)
		}
	}
	stop := run()
	for range 6 {
		f.push("ExampleJob")
	}
	running(2)
	four, one := 4, 1
	save(&four)
	running(4)
	save(&one)
	until(t, "the lower number", size(1))
	for range 3 {
		finish <- struct{}{}
	}
	running(4) // One job still runs, so the one slot is busy.
	finish <- struct{}{}
	running(5)
	close(finish)
	until(t, "all jobs end", func() bool { return f.left() == 0 })
	stop()

	stop = run()
	defer func() { stop() }()
	until(t, "the saved number after a restart", size(1))
	save(nil)
	until(t, "the number of the environment", size(2))
	if err := SetSlots(t.Context(), f.Queue, false, "missing", "default", &one); !errors.Is(err, ErrNoPool) {
		t.Fatal(err)
	}
}

// The pool already waits for its next job when the limit becomes lower.
func TestAWaitingPoolStartsNoJobAboveALowerLimit(t *testing.T) {
	f := start(t, "all")
	started, finish := make(chan struct{}, 2), make(chan struct{})
	define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error {
		started <- struct{}{}
		<-finish
		return nil
	}, Options{})
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { defer close(ended); f.Run(ctx) }()
	f.push("ExampleJob")
	<-started
	one := 1
	if err := SetSlots(ctx, f.Queue, false, f.nodes()[0].Host, "default", &one); err != nil {
		t.Fatal(err)
	}
	until(t, "the lower number", func() bool { return f.nodes()[0].Pools[0].Slots == 1 })
	time.Sleep(1200 * time.Millisecond) // A Reserve that started before the change waits one second.
	f.push("ExampleJob")
	select {
	case <-started:
		t.Error("a second job runs in one slot")
	case <-time.After(1500 * time.Millisecond):
	}
	close(finish)
	until(t, "both jobs end", func() bool { return f.left() == 0 })
	stop()
	<-ended
}
