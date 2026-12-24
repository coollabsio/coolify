package jobsync

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func TestTemplateChannel(t *testing.T) {
	for version, want := range map[string]string{"4.6.0": "stable", "4.6.0-alpha.1": "nightly", "4.6.0-rc.2": "preview", "4.6.0-beta.2.20261201.3": "nightly", "pr-44": "", "4.6.0-beta.2.2026120.3": ""} {
		if got := templateChannel(version); got != want {
			t.Errorf("%s channel %q, want %q", version, got, want)
		}
	}
}

func TestSyncJobs(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	var id [8]byte
	rand.Read(id[:])
	schema := fmt.Sprintf("job_pilot_%x", id)
	ctx := t.Context()
	handlers := map[string]jobqueue.Handler{"PullTemplatesFromCDN": PullTemplatesFromCDN}
	q, err := jobqueue.Open(ctx, dsn, schema, handlers)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	name := pgx.Identifier{schema}.Sanitize()
	if err = q.Install(ctx, Install); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(context.Background(), "DROP SCHEMA "+name+" CASCADE")
	execute := func(query string) {
		t.Helper()
		if _, err := conn.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	execute("SET search_path TO " + name)
	check := func(query string) {
		t.Helper()
		var ok bool
		if err := conn.QueryRow(ctx, query).Scan(&ok); err != nil || !ok {
			t.Fatalf("expected %s: %v", query, err)
		}
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	n := 0
	run := func(payload string) {
		t.Helper()
		n++
		if _, err := q.Enqueue(ctx, jobqueue.Job{Kind: "PullTemplatesFromCDN", Key: fmt.Sprint(n), Payload: json.RawMessage(payload), AvailableAt: now}); err != nil {
			t.Fatal(err)
		}
		if res, err := q.Work(ctx, now); err != nil || res.State != "finished" {
			t.Fatalf("%+v %v", res, err)
		}
	}
	execute(`INSERT INTO jobsync_instance(running) VALUES ('4.6.0')`)
	const templates = `{"nginx":{"name":"nginx"}}`
	run(`{"status":200,"body":` + templates + `}`)
	run(`{"status":200,"body":[]}`)
	run(`{"status":200,"body":{}}`)
	run(`{"status":200,"body":{"0":"invalid"}}`)
	check("SELECT count(*)=1 AND bool_and(payload->>'channel'='stable') FROM jobsync_effects WHERE kind='templates'")
	t.Run("PHP file and cache parity", func(t *testing.T) {
		if _, err := os.Stat("../../../vendor/autoload.php"); os.IsNotExist(err) {
			t.Skip("requires Composer dependencies")
		}
		input, err := json.Marshal(map[string]any{"now": now, "version": "4.6.0", "templates": json.RawMessage(templates)})
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("php", "testdata/cdn.php")
		cmd.Stdin = bytes.NewReader(input)
		expected, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var match bool
		if err := conn.QueryRow(ctx, `SELECT jsonb_build_object(
 'files',jsonb_build_object('templates.json',t.payload->'templates'),
 'shared',t.payload->'templates','fetched_at',t.payload->'fetched_at')=$1::jsonb
 FROM jobsync_effects t WHERE t.kind='templates'`, expected).Scan(&match); err != nil || !match {
			t.Fatalf("file or cache differs from PHP: %v", err)
		}
	})
}
