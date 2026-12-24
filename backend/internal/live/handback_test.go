package live

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"app/internal/handoff"
)

func handBackSoon(t *testing.T) {
	before := handBackAfter
	handBackAfter = 0
	t.Cleanup(func() { handBackAfter = before })
}

func TestReturnGivesWaitingAndDelayedJobsToPHP(t *testing.T) {
	handBackSoon(t)
	f := start(t, "all")
	define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error { t.Error("ran in Go"); return nil }, Options{Unique: &Unique{For: time.Minute}})
	f.push("ExampleJob")
	f.push("MissingJob")
	if err := f.Queue.Push(t.Context(), handoff.Job{Class: `App\Jobs\ExampleJob`, Args: handoff.Args{"id": 1}, Delay: 2 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if err := f.Queue.Push(t.Context(), handoff.Job{Class: `App\Models\Server`}); err != nil {
		t.Fatal(err)
	}
	if f.left() != 3 || f.phpQueue() != 1 {
		t.Fatal(`"all" selects jobs and nothing else`, f.left(), f.phpQueue())
	}
	begin := time.Now()
	if err := f.Return(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The second ExampleJob has the unique lock of the first one only while that waits in Go.
	if f.left() != 0 || f.phpQueue() < 3 || len(f.failures()) != 0 {
		t.Fatal(f.left(), f.phpQueue(), f.failures())
	}
	if n := f.Redis.Exists(t.Context(), f.CachePrefix+`laravel_unique_job:App\Jobs\ExampleJob:`).Val(); n != 0 {
		t.Error("PHP could not take the unique lock")
	}
	if time.Since(begin) > 20*time.Second {
		t.Error("Return did not end when the queue was empty")
	}
}

// The pools of this node have only one queue, and PHP must still get the jobs of all queues.
func TestReturnServesEachQueue(t *testing.T) {
	handBackSoon(t)
	f := start(t, "all")
	define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error { t.Error("ran in Go"); return nil }, Options{})
	for _, queue := range handoff.Queues {
		if err := f.Queue.Push(t.Context(), handoff.Job{Class: `App\Jobs\ExampleJob`, Queue: queue}); err != nil {
			t.Fatal(err)
		}
	}
	f.Pools = []Pool{{Name: "high", Queues: []string{"high"}, Slots: 1}}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := f.Return(ctx); err != nil || f.left() != 0 || f.phpQueue() != int64(len(handoff.Queues)) {
		t.Fatal(err, f.left(), f.phpQueue())
	}
}

// Only a running worker owns the waiting jobs, and on Coolify Cloud its state can change at any time.
func TestReturnFollowsTheStateOfTheOtherWorker(t *testing.T) {
	handBackSoon(t)
	f := start(t, "all")
	f.Instance.Cloud = true
	define(t, "ExampleJob", func(context.Context, *Deps, json.RawMessage) error { t.Error("ran in Go"); return nil }, Options{})
	other := &Worker{Deps: f.Deps, id: "other", host: "other"}
	other.report(t.Context())
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- f.Return(ctx) }()

	given := int64(0)
	for _, change := range []struct {
		name string
		do   func()
	}{
		{"paused", func() { other.paused.Store(true); other.report(t.Context()) }},
		{"stopping", func() { other.stopping.Store(true); other.report(t.Context()) }},
		{"gone", func() { f.Queue.Redis.Del(ctx, nodeKey(f.Queue, "other")) }},
	} {
		f.push("ExampleJob")
		time.Sleep(3 * time.Second) // Longer than the time between two checks.
		if f.phpQueue() != given || f.left() != 1 {
			t.Fatalf("before %s: a running worker lost its job: %d in PHP, %d in Go", change.name, f.phpQueue(), f.left())
		}
		change.do()
		given++
		until(t, change.name+": PHP gets the job", func() bool { return f.phpQueue() == given && f.left() == 0 })
		if nodes := f.nodes(); len(nodes) > 1 || len(nodes) == 1 && nodes[0].ID != "other" {
			t.Fatalf("the hand-back reports itself: %+v", nodes)
		}
		other.paused.Store(false)
		other.stopping.Store(false)
		other.report(t.Context())
		time.Sleep(3500 * time.Millisecond) // The next check, and a Reserve that waits one second.
	}
	stop()
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
}
