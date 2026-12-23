package jobdispatch

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func instant(s string) time.Time {
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return v
}

// Same local dates and UTC clocks as ScheduledJobManagerDispatchTest.
func TestOccurrence(t *testing.T) {
	berlin := location("Europe/Berlin")
	original := instant("2026-10-25T00:30:00Z")
	repeat := instant("2026-10-25T01:31:00Z")
	if !due("30 2 * * *", berlin, repeat, original).IsZero() {
		t.Fatal("fixed backup ran twice in repeated local hour")
	}
	if !due("30 * * * *", berlin, repeat, original).Equal(repeat.Add(-time.Minute)) {
		t.Fatal("hourly schedule missed repeated hour")
	}
	if !due("30 2 * * *", berlin, instant("2026-03-29T01:01:00Z"), time.Time{}).IsZero() {
		t.Fatal("dispatched nonexistent time")
	}
	ny := location("America/New_York")
	midnight := instant("2026-10-03T04:00:00Z")
	if !due("daily", ny, midnight.Add(10*time.Minute), time.Time{}).Equal(midnight) {
		t.Fatal("missed inclusive catch-up boundary")
	}
	if !due("daily", ny, midnight.Add(10*time.Minute+time.Second), time.Time{}).IsZero() {
		t.Fatal("dispatched stale backup")
	}
	if !due("*/5 * * * *", ny, midnight.Add(9*time.Minute), time.Time{}).Equal(midnight.Add(5 * time.Minute)) {
		t.Fatal("did not select latest eligible occurrence")
	}
}

type fixture struct {
	*testing.T
	q    *jobqueue.Queue
	conn *pgx.Conn
}

func setup(t *testing.T, name string) *fixture {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	var id [8]byte
	rand.Read(id[:])
	schema := fmt.Sprintf("job_pilot_%x", id)
	ctx := t.Context()
	q, err := jobqueue.Open(ctx, dsn, schema, map[string]jobqueue.Handler{"ServerManagerJob": ServerManager, "ScheduledJobManager": ScheduledManager})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(q.Close)
	sql, err := os.ReadFile("testdata/" + name + ".sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Install(ctx, Install, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, string(sql))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	db, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer db.Close(context.Background())
		if _, err := db.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	if _, err := db.Exec(ctx, "SET search_path = "+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	return &fixture{t, q, db}
}

func (f *fixture) tick(kind, key, payload string, when time.Time) {
	f.Helper()
	if _, err := f.q.Enqueue(f.Context(), jobqueue.Job{Kind: kind, Key: key, Payload: json.RawMessage(payload), AvailableAt: when}); err != nil {
		f.Fatal(err)
	}
	result, err := f.q.Work(f.Context(), when)
	if err != nil || result.State != "finished" {
		f.Fatalf("worker result %+v: %v", result, err)
	}
}

func (f *fixture) decisions(want ...string) {
	f.Helper()
	var got []string
	if err := f.conn.QueryRow(f.Context(), `SELECT array_agg(kind||':'||target_id||':'||skipped ORDER BY id) FROM jobdispatch_decisions`).Scan(&got); err != nil {
		f.Fatal(err)
	}
	if !slices.Equal(got, want) {
		f.Fatalf("dispatch order: got %q want %q", got, want)
	}
}

func TestSchedules(t *testing.T) {
	f := setup(t, "schedules")
	at := instant("2026-03-11T06:08:00Z")
	f.tick("ScheduledJobManager", "start", `{"cloud":true}`, at)
	if _, err := f.conn.Exec(t.Context(), `UPDATE jobdispatch_schedules SET resource_status='running' WHERE id=20`); err != nil {
		t.Fatal(err)
	}
	// A stopped task stays skipped even if it recovers within the same slot.
	f.tick("ScheduledJobManager", "recover", `{"cloud":true}`, at.Add(time.Minute))
	f.tick("ScheduledJobManager", "late", `{"cloud":true}`, at.Add(-time.Minute))
	f.decisions("DatabaseBackupJob:1:", "ScheduledTaskJob:10:", "DatabaseBackupJob:2:server_not_functional",
		"ScheduledTaskJob:20:application_not_running", "ScheduledTaskJob:30:subscription_unpaid",
		"VolumeBackupJob:11:", "DockerCleanupJob:0:")
	var payload map[string]bool
	if err := f.conn.QueryRow(t.Context(), `SELECT payload FROM jobdispatch_decisions WHERE kind='DockerCleanupJob'`).Scan(&payload); err != nil || !payload["delete_unused_volumes"] || payload["delete_unused_networks"] {
		t.Fatal("cleanup options were lost")
	}
	if _, err := f.conn.Exec(t.Context(), `UPDATE jobdispatch_schedules SET server_id=2 WHERE id=20`); err == nil {
		t.Fatal("cross-team schedule accepted")
	}
}

func TestSeparateTaskManager(t *testing.T) {
	f := setup(t, "schedules")
	f.tick("ScheduledJobManager", "tasks", `{"type":"tasks"}`, instant("2026-03-11T06:00:00Z"))
	f.decisions("ScheduledTaskJob:10:", "ScheduledTaskJob:20:application_not_running", "ScheduledTaskJob:30:")
}

func TestServerDispatch(t *testing.T) {
	f := setup(t, "servers")
	at := instant("2026-03-11T06:00:00Z")
	f.tick("ServerManagerJob", "start", `{"cloud":true}`, at)
	f.tick("ServerManagerJob", "duplicate", `{"cloud":true}`, at.Add(30*time.Second))
	f.decisions("ServerCloudProviderStatusCheckJob:3:", "ServerConnectionCheckJob:5:", "ServerConnectionCheckJob:6:",
		"ServerConnectionCheckJob:7:", "ServerConnectionCheckJob:30:", "CheckAndStartSentinelJob:0:",
		"PullSentinelReportJob:0:", "ServerPatchCheckJob:0:", "ServerCheckJob:6:", "ServerStorageCheckJob:6:", "ServerPatchCheckJob:6:",
		"ServerAutoSecurityUpdatesCheckJob:30:", "ImageScanDigestJob:0:")
	f.tick("ServerManagerJob", "before", `{"cloud":true}`, at.Add(169*time.Second))
	f.tick("ServerManagerJob", "boundary", `{"cloud":true}`, at.Add(170*time.Second))
	f.tick("ServerManagerJob", "catchup", `{"cloud":true}`, at.Add(6*time.Minute))
	var pulls, checks, provider int
	if err := f.conn.QueryRow(t.Context(), `SELECT count(*) FILTER(WHERE kind='PullSentinelReportJob'),
        count(*) FILTER(WHERE kind='ServerConnectionCheckJob' AND target_id=1),
        count(*) FILTER(WHERE kind='ServerCloudProviderStatusCheckJob') FROM jobdispatch_decisions`).Scan(&pulls, &checks, &provider); err != nil {
		t.Fatal(err)
	}
	if pulls != 3 || checks != 1 || provider != 2 {
		t.Fatalf("pulls=%d backoff=%d provider=%d", pulls, checks, provider)
	}
}

func TestWorkersClaimOneLocalOccurrence(t *testing.T) {
	f := setup(t, "schedules")
	ctx := t.Context()
	when := instant("2026-03-11T06:08:00Z")
	var schema string
	if err := f.conn.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	const kind = "ScheduledJobManager"
	peer, err := jobqueue.Open(ctx, os.Getenv("TEST_DATABASE_URL"), schema, map[string]jobqueue.Handler{kind: ScheduledManager})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	for _, key := range []string{"a", "b"} {
		if _, err := f.q.Enqueue(ctx, jobqueue.Job{Kind: kind, Key: key, Payload: json.RawMessage(`{"type":"backups"}`), AvailableAt: when}); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 2)
	for _, worker := range []*jobqueue.Queue{f.q, peer} {
		go func() {
			result, err := worker.Work(ctx, when)
			if err == nil && result.State != "finished" {
				err = fmt.Errorf("worker status %s", result.State)
			}
			done <- err
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	f.decisions("DatabaseBackupJob:1:", "DatabaseBackupJob:2:server_not_functional")
}

func TestVolumeRecovery(t *testing.T) {
	f := setup(t, "schedules")
	// 101 pending restarts, one unreachable server, one S3-only recovery on
	// that server. A stopped container keeps its next backup from starting.
	if _, err := f.conn.Exec(t.Context(), `
        INSERT INTO jobdispatch_schedules (kind,id,team_id,server_id,frequency) VALUES
          ('volume-backups',12,1,3,'hourly');
        INSERT INTO jobdispatch_volume_executions(id,backup_id,stop_pending)
          SELECT n,11,true FROM generate_series(1,101) n;
        INSERT INTO jobdispatch_volume_executions(id,backup_id,stop_pending,s3_pending)
          VALUES (102,12,true,false),(103,12,false,true)`); err != nil {
		t.Fatal(err)
	}
	at := instant("2026-03-11T06:00:00Z")
	for i, want := range []int{100, 102, 102, 202} {
		offset := []int{0, 1, 4, 5}[i]
		f.tick("ScheduledJobManager", fmt.Sprint(i), `{"type":"volume-backups"}`, at.Add(time.Duration(offset)*time.Minute))
		var total, invalid int
		if err := f.conn.QueryRow(t.Context(), `SELECT count(*),count(*) FILTER(WHERE kind<>'VolumeBackupRecoveryJob' OR target_id=102)
            FROM jobdispatch_decisions`).Scan(&total, &invalid); err != nil || total != want || invalid != 0 {
			t.Fatalf("minute %d got %d decisions (%d invalid), want %d: %v", offset, total, invalid, want, err)
		}
	}
}
