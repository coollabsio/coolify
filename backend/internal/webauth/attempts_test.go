package webauth

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"app/internal/runtimestore"
)

func attemptContext(t *testing.T) *Context {
	t.Helper()
	client, err := runtimestore.Open("sqlite:" + filepath.Join(t.TempDir(), "runtime.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return &Context{Context: context.Background(), App: &App{Redis: client, Now: time.Now}}
}

func TestParallelAttemptsCannotPassTheLimit(t *testing.T) {
	c := attemptContext(t)
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var allowed int64
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := c.Attempt("parallel", 1, 60, func() error {
				entered <- struct{}{}
				<-release
				return nil
			})
			if err != nil {
				t.Error(err)
			}
			if ok {
				allowed++
			}
		}()
	}
	<-entered
	select {
	case <-entered:
		t.Error("a second request entered the callback")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	if allowed != 1 {
		t.Errorf("%d requests were allowed, want 1", allowed)
	}
}

func TestAFailedAttemptGivesItsCountBack(t *testing.T) {
	c := attemptContext(t)
	calls := 0
	failing := errors.New("failed")
	if ok, err := c.Attempt("retry", 1, 60, func() error {
		calls++
		return failing
	}); !ok || !errors.Is(err, failing) {
		t.Fatalf("first attempt: ok=%v err=%v", ok, err)
	}
	if ok, err := c.Attempt("retry", 1, 60, func() error {
		calls++
		return nil
	}); !ok || err != nil {
		t.Fatalf("second attempt: ok=%v err=%v", ok, err)
	}
	if calls != 2 {
		t.Errorf("the callback ran %d times, want 2", calls)
	}
}
