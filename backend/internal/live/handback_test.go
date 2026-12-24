package live

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"app/internal/handoff"
)

func TestReturnGivesWaitingAndDelayedJobsToPHP(t *testing.T) {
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
