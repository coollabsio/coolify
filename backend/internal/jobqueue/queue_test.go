package jobqueue

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestRefuseOtherDatabasesAndSchemas(t *testing.T) {
	for _, tc := range [][2]string{
		{"", "job_pilot_0123456789abcdef"},
		{"postgres://127.0.0.1/coolify", "job_pilot_0123456789abcdef"},
		{"postgres://192.0.2.1/coolify_testing", "job_pilot_0123456789abcdef"},
		{"postgres://127.0.0.1/coolify_testing", "public"},
		{"postgres://127.0.0.1/coolify_testing", "job_pilot_0123456789abcdef,public"},
	} {
		if _, err := Open(t.Context(), tc[0], tc[1], nil); !errors.Is(err, errUnsafe) {
			t.Fatal("expected to reject the target before connecting")
		}
	}
}

func fixture(t *testing.T, handler Handler) (*Queue, *Queue) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	var id [8]byte
	rand.Read(id[:])
	schema := fmt.Sprintf("job_pilot_%x", id)
	open := func() *Queue {
		q, err := Open(t.Context(), dsn, schema, map[string]Handler{"Write": handler})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(q.Close)
		return q
	}
	q := open()
	err := q.Install(t.Context(), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "CREATE TABLE effects (job_id bigint UNIQUE)")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := q.conn.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	return q, open()
}

var now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func job(key string) Job {
	return Job{Kind: "Write", Key: key, Payload: json.RawMessage(`{"team_id":0}`), AvailableAt: now, MaxAttempts: 2}
}

func insert(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	_, err := tx.Exec(ctx, "INSERT INTO effects VALUES ($1)", JobID(ctx))
	return err
}

func TestDuplicateAndConcurrentWorkers(t *testing.T) {
	ctx := t.Context()
	var other *Queue
	handler := func(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
		if err := insert(ctx, tx, payload); err != nil {
			return err
		}
		// The other worker cannot see or repeat this uncommitted claim.
		if other != nil {
			worker := other
			other = nil
			result, err := worker.Work(ctx, now)
			if err != nil || result.State != "finished" || result.ID == JobID(ctx) {
				t.Fatalf("concurrent job: %+v, %v", result, err)
			}
		}
		return nil
	}
	q, second := fixture(t, handler)
	other = second
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := q.Enqueue(ctx, Job{Kind: "Other", Key: "a", Payload: json.RawMessage("{}"), AvailableAt: now}); err == nil {
		t.Fatal("unregistered job accepted")
	}
	first, err := q.Enqueue(ctx, job("a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Enqueue(ctx, job("b")); err != nil {
		t.Fatal(err)
	}
	if result, err := q.Work(ctx, now); err != nil || result.ID != first.ID || result.State != "finished" {
		t.Fatalf("first: %+v, %v", result, err)
	}
	if result, err := second.Enqueue(ctx, job("a")); err != nil || result.ID != first.ID || result.State != "finished" {
		t.Fatalf("replayed duplicate: %+v, %v", result, err)
	}
	changed := job("a")
	changed.Payload = json.RawMessage(`{"team_id":1}`)
	if _, err := q.Enqueue(ctx, changed); err == nil {
		t.Fatal("duplicate key accepted for different data")
	}
	if result, err := second.Work(ctx, now); err != nil || result.State != "idle" {
		t.Fatalf("unexpected work: %+v, %v", result, err)
	}
	var count int
	if err := q.conn.QueryRow(ctx, "SELECT count(*) FROM effects WHERE job_id>0").Scan(&count); err != nil || count != 2 {
		t.Fatalf("committed effects: %d, %v", count, err)
	}
}

func TestHandlerFailureAndRetry(t *testing.T) {
	ctx := t.Context()
	recovered := false
	q, other := fixture(t, func(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
		if err := insert(ctx, tx, payload); err != nil {
			return err
		}
		if !recovered {
			_, err := tx.Exec(ctx, "SELECT 1 / 0")
			return err
		}
		return nil
	})
	if _, err := q.Enqueue(ctx, job("retry")); err != nil {
		t.Fatal(err)
	}
	if result, err := q.Work(ctx, now); err != nil || result.State != "retry" || result.Attempts != 1 {
		t.Fatalf("retry: %+v, %v", result, err)
	}
	if result, err := q.Work(ctx, now.Add(59*time.Second)); err != nil || result.State != "idle" {
		t.Fatalf("early retry: %+v, %v", result, err)
	}
	recovered = true
	if result, err := other.Work(ctx, now.Add(time.Minute)); err != nil || result.State != "finished" || result.Attempts != 2 {
		t.Fatalf("recovery: %+v, %v", result, err)
	}
	recovered = false
	final := job("terminal")
	final.MaxAttempts = 1
	if _, err := q.Enqueue(ctx, final); err != nil {
		t.Fatal(err)
	}
	if result, err := q.Work(ctx, now); err != nil || result.State != "failed" {
		t.Fatalf("failure: %+v, %v", result, err)
	}
	if result, err := other.Work(ctx, now.Add(time.Hour)); err != nil || result.State != "idle" {
		t.Fatalf("replayed failure: %+v, %v", result, err)
	}
	var count int
	if err := other.conn.QueryRow(ctx, "SELECT count(*) FROM effects").Scan(&count); err != nil || count != 1 {
		t.Fatalf("handler writes survived rollback: %d, %v", count, err)
	}
}

func TestCanceledWorkReturnsToQueue(t *testing.T) {
	ctx := t.Context()
	stop, cancel := context.WithCancel(ctx)
	defer cancel()
	q, interrupted := fixture(t, func(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
		err := insert(ctx, tx, payload)
		cancel()
		return err
	})
	if _, err := q.Enqueue(ctx, job("cancel")); err != nil {
		t.Fatal(err)
	}
	if _, err := interrupted.Work(stop, now); err == nil {
		t.Fatal("canceled work acknowledged")
	}
	if result, err := q.Work(ctx, now); err != nil || result.State != "finished" || result.Attempts != 1 {
		t.Fatalf("failed to reclaim canceled work: %+v, %v", result, err)
	}
}

func TestConfiguredAttemptsAndBackoff(t *testing.T) {
	ctx := t.Context()
	q, _ := fixture(t, func(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
		if !Now(ctx).Equal(now.Add(time.Duration(Attempt(ctx)-1) * 10 * time.Second)) {
			t.Fatal("worker clock or attempt number changed")
		}
		return errors.New("fixture delivery failed")
	})
	j := job("delivery")
	j.MaxAttempts, j.BackoffSeconds = 5, 10
	if _, err := q.Enqueue(ctx, j); err != nil {
		t.Fatal(err)
	}
	for i, state := range []string{"retry", "retry", "retry", "retry", "failed"} {
		tick := now.Add(time.Duration(i) * 10 * time.Second)
		if result, err := q.Work(ctx, tick.Add(-time.Millisecond)); err != nil || result.State != "idle" {
			t.Fatalf("premature delivery: %+v, %v", result, err)
		}
		if result, err := q.Work(ctx, tick); err != nil || result.State != state || result.Attempts != i+1 {
			t.Fatalf("unexpected delivery: %+v, %v", result, err)
		}
	}
}
