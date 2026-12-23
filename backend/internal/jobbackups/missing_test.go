package jobbackups

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func TestWebhookParity(t *testing.T) {
	if _, err := os.Stat("../../../vendor/autoload.php"); os.IsNotExist(err) {
		t.Skip("requires Composer dependencies")
	}
	output, err := exec.Command("php", "testdata/webhooks.php").Output()
	if err != nil {
		t.Fatal(err)
	}
	ctx, tx := fixture(t)
	runBoth(t, ctx, tx, tick)
	var data []byte
	if err := tx.QueryRow(ctx, "SELECT jsonb_agg(webhook ORDER BY kind) FROM jobbackups_notifications").Scan(&data); err != nil {
		t.Fatal(err)
	}
	var php, native []map[string]any
	if json.Unmarshal(output, &php) != nil || json.Unmarshal(data, &native) != nil || !reflect.DeepEqual(php, native) {
		t.Fatalf("different webhooks: PHP %s Go %s", output, data)
	}
}

func fixture(t *testing.T) (context.Context, pgx.Tx) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires scripts/test-laravel-go")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Host != "127.0.0.1" || cfg.Database != "coolify_testing" || len(cfg.Fallbacks) > 0 {
		t.Fatal("expected disposable PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback(context.Background()) })
	var suffix [8]byte
	rand.Read(suffix[:])
	schema := fmt.Sprintf("job_pilot_%x", suffix)
	if _, err := tx.Exec(ctx, `CREATE SCHEMA `+schema+`; SET LOCAL search_path TO `+schema); err != nil {
		t.Fatal(err)
	}
	if err := Install(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `
        INSERT INTO jobbackups_teams VALUES (0,'{email,webhook}'),(2,'{}');
        INSERT INTO jobbackups_schedules(kind,id,uuid,team_id,enabled,missing_backup_notification_days,created_at)
        VALUES ('database',1,'db-a',0,true,2,'2026-01-08T00:00:00Z'),
               ('volume',1,'vol-a',0,true,2,'2026-01-01T00:00:00Z');
        UPDATE jobbackups_schedules SET description='fixture database' WHERE kind='database';
        INSERT INTO jobbackups_executions VALUES ('volume',1,1,'2026-01-09T00:00:00Z'),('volume',1,2,'2026-01-08T02:00:00+02:00')
    `); err != nil {
		t.Fatal(err)
	}
	return ctx, tx
}

var tick = json.RawMessage(`{"now":"2026-01-10T00:00:00Z"}`)

func runBoth(t *testing.T, ctx context.Context, tx pgx.Tx, at json.RawMessage) {
	t.Helper()
	if err := CheckMissingDatabaseBackups(ctx, tx, at); err != nil {
		t.Fatal(err)
	}
	if err := CheckMissingVolumeBackups(ctx, tx, at); err != nil {
		t.Fatal(err)
	}
}

func assertCount(t *testing.T, ctx context.Context, tx pgx.Tx, query string, want int) {
	t.Helper()
	var count int
	if err := tx.QueryRow(ctx, query).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Fatalf("expected %d, got %d: %s", want, count, query)
	}
}

func TestChecksAndRearming(t *testing.T) {
	ctx, tx := fixture(t)
	_, err := tx.Exec(ctx, `
        INSERT INTO jobbackups_schedules(kind,id,uuid,team_id,enabled,missing_backup_notification_days,created_at,transferred)
        SELECT kind,n,'ignored-' || n,
               CASE n WHEN 6 THEN 2 WHEN 7 THEN 99 ELSE 0 END,
               n<>2, CASE WHEN n=3 THEN 0 ELSE 2 END,
               CASE n WHEN 4 THEN '2026-01-08T00:00:01Z'::timestamptz WHEN 8 THEN NULL ELSE '2025-01-01T00:00:00Z' END,
               n=5
        FROM (VALUES ('database'),('volume')) AS kinds(kind) CROSS JOIN generate_series(2,8) n
    `)
	if err != nil {
		t.Fatal(err)
	}
	runBoth(t, ctx, tx, tick)
	runBoth(t, ctx, tx, tick)
	assertCount(t, ctx, tx, "SELECT count(*) FROM jobbackups_claims", 2)
	assertCount(t, ctx, tx, "SELECT count(*) FROM jobbackups_notifications", 2)
	assertCount(t, ctx, tx, `SELECT count(*) FROM jobbackups_notifications
        WHERE team_id=0 AND channels='{email,webhook}' AND (
        (kind='database' AND webhook->>'database_name'='fixture database' AND webhook->'last_execution_at'='null') OR
        (kind='volume' AND webhook->>'storage'='Volume Unknown storage' AND webhook->>'last_execution_at'='2026-01-08 00:00:00'))`, 2)
	_, err = tx.Exec(ctx, `
        DELETE FROM jobbackups_schedules WHERE id=4;
        UPDATE jobbackups_teams SET backup_failure_channels='{email}' WHERE team_id=2;
        UPDATE jobbackups_schedules SET directory=true, storage_name='/srv/data',
            resource_name='Test web', resource_url='https://coolify.invalid/project/alpha'
            WHERE kind='volume' AND id=6;
        UPDATE jobbackups_schedules SET last_execution_at='2026-01-10T00:01:00Z' WHERE kind='database' AND id=1;
        INSERT INTO jobbackups_executions VALUES ('volume',1,3,'2026-01-10T00:01:00Z')
    `)
	if err != nil {
		t.Fatal(err)
	}
	runBoth(t, ctx, tx, json.RawMessage(`{"now":"2026-01-12T00:00:59Z"}`))
	assertCount(t, ctx, tx, "SELECT count(*) FROM jobbackups_notifications WHERE team_id=2", 2)
	assertCount(t, ctx, tx, `SELECT count(*) FROM jobbackups_notifications
        WHERE team_id=2 AND kind='volume' AND channels='{email}' AND webhook->>'storage'='Directory /srv/data'
        AND webhook->>'resource_name'='Test web' AND webhook->>'url'='https://coolify.invalid/project/alpha'`, 1)
	assertCount(t, ctx, tx, "SELECT count(*) FROM jobbackups_notifications WHERE team_id=0", 2)
	runBoth(t, ctx, tx, json.RawMessage(`{"now":"2026-01-12T00:01:00Z"}`))
	assertCount(t, ctx, tx, `SELECT count(*) FROM jobbackups_notifications WHERE webhook->>'last_execution_at'='2026-01-10 00:01:00'`, 2)
	assertCount(t, ctx, tx, "SELECT count(*) FROM jobbackups_notifications", 6)
	// Activity at the exact claim timestamp does not start a new incident.
	if _, err := tx.Exec(ctx, `UPDATE jobbackups_schedules SET last_execution_at='2026-01-12T00:01:00Z' WHERE kind='database' AND id=1`); err != nil {
		t.Fatal(err)
	}
	runBoth(t, ctx, tx, json.RawMessage(`{"now":"2026-01-15T00:01:00Z"}`))
	assertCount(t, ctx, tx, "SELECT count(*) FROM jobbackups_notifications", 6)
}

func TestRollbackAndChunking(t *testing.T) {
	ctx, tx := fixture(t)
	if _, err := tx.Exec(ctx, `
        INSERT INTO jobbackups_schedules(kind,id,uuid,team_id,enabled,missing_backup_notification_days,created_at)
        SELECT 'database',n,'db-'||n,0,true,2,'2026-01-01T00:00:00Z' FROM generate_series(2,102) n;
        INSERT INTO jobbackups_executions VALUES ('database',1,1,'2026-01-09T00:00:00Z'), ('database',1,2,'2026-01-07T00:00:00Z');
        SAVEPOINT failed_delivery;
        ALTER TABLE jobbackups_notifications ADD CHECK(backup_id<>101)
    `); err != nil {
		t.Fatal(err)
	}
	if err := CheckMissingDatabaseBackups(ctx, tx, tick); err == nil {
		t.Fatal("capture failure should fail the job")
	}
	if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT failed_delivery"); err != nil {
		t.Fatal(err)
	}
	assertCount(t, ctx, tx, "SELECT count(*) FROM jobbackups_claims", 0)
	if err := CheckMissingDatabaseBackups(ctx, tx, tick); err != nil {
		t.Fatal(err)
	}
	assertCount(t, ctx, tx, "SELECT count(*) FROM jobbackups_notifications WHERE kind='database' AND backup_id<>1", 101)
	assertCount(t, ctx, tx, "SELECT count(*) FROM jobbackups_notifications WHERE backup_id=1", 0)
}

func TestInvalidTickAndSchema(t *testing.T) {
	ctx, tx := fixture(t)
	if err := CheckMissingVolumeBackups(ctx, tx, json.RawMessage(`{}`)); err == nil {
		t.Fatal("accepted missing check time")
	}
	if _, err := tx.Exec(ctx, "SET LOCAL search_path TO public"); err != nil {
		t.Fatal(err)
	}
	if err := Install(ctx, tx); err == nil {
		t.Fatal("installed into public schema")
	}
	if err := CheckMissingDatabaseBackups(ctx, tx, tick); err == nil {
		t.Fatal("ran outside test schema")
	}
}

// Different hourly checks may both see the same overdue schedule. Even if
// two workers pick them up together, only one may claim this incident.
func TestOverlappingWorkers(t *testing.T) {
	ctx, tx := fixture(t)
	var schema string
	if err := tx.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	conn := tx.Conn()
	t.Cleanup(func() {
		if _, err := conn.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	const kind = "CheckMissingDatabaseBackupsJob"
	open := func() *jobqueue.Queue {
		q, err := jobqueue.Open(ctx, os.Getenv("TEST_DATABASE_URL"), schema, map[string]jobqueue.Handler{kind: CheckMissingDatabaseBackups})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(q.Close)
		return q
	}
	one, two := open(), open()
	if err := one.Install(ctx, Install); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 10, 1, 0, 0, 0, time.UTC)
	for i, at := range []json.RawMessage{tick, json.RawMessage(`{"now":"2026-01-10T01:00:00Z"}`)} {
		if _, err := one.Enqueue(ctx, jobqueue.Job{Kind: kind, Key: fmt.Sprint(i), Payload: at, AvailableAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	finished := make(chan bool, 2)
	for _, q := range []*jobqueue.Queue{one, two} {
		go func() {
			result, err := q.Work(ctx, now)
			finished <- err == nil && result.State == "finished"
		}()
	}
	for range 2 {
		if !<-finished {
			t.Error("worker did not finish")
		}
	}
	var count int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{schema, "jobbackups_notifications"}.Sanitize()).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one capture across two jobs, got %d (%v)", count, err)
	}
}
