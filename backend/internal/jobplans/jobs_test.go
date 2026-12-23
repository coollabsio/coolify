package jobplans

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func TestQueuedPlans(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	t.Setenv("COOLIFY_ROOT", "../../..")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var id [8]byte
	rand.Read(id[:])
	schema := fmt.Sprintf("job_pilot_%x", id)
	q, err := jobqueue.Open(ctx, dsn, schema, map[string]jobqueue.Handler{
		"ApplicationDeploymentJob":      ApplicationDeploymentJob,
		"DatabaseStartJob":              DatabaseStartJob,
		"CancelSupersededDeploymentJob": CancelSupersededDeploymentJob,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	if err := q.Install(ctx, Install); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	quoted := pgx.Identifier{schema}.Sanitize()
	defer func() {
		if _, err := conn.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	if _, err := conn.Exec(ctx, "SET search_path TO "+quoted); err != nil {
		t.Fatal(err)
	}
	create := func(operation, fixture string, team int64) int64 {
		t.Helper()
		var id int64
		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			var err error
			id, err = CreateRequest(ctx, tx, team, operation, fixture)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	run := func(kind, key string, id, team int64, want string) int64 {
		t.Helper()
		payload := json.RawMessage(fmt.Sprintf(`{"team_id":%d,"request_id":%d}`, team, id))
		job, err := q.Enqueue(ctx, jobqueue.Job{Kind: kind, Key: key, Payload: payload, AvailableAt: now})
		if err != nil {
			t.Fatal(err)
		}
		got, err := q.Work(ctx, now)
		if err != nil || got.State != want || got.ID != job.ID {
			t.Fatalf("job %s: %+v, %v", key, got, err)
		}
		return job.ID
	}
	check := func(id, jobID int64, status, message, event string, executed bool) {
		t.Helper()
		var matches bool
		err := conn.QueryRow(ctx, `SELECT COALESCE(job_id,0)=$2 AND status=$3 AND COALESCE(message,'')=$4
			AND COALESCE(event,'')=$5 AND (call_count>0)=$6 AND (completed_at IS NOT NULL)=($2::bigint>0)
			FROM jobplans_requests WHERE id=$1`, id, jobID, status, message, event, executed).Scan(&matches)
		if err != nil || !matches {
			t.Fatalf("request %d did not reach %s: %v", id, status, err)
		}
	}
	const app = "ApplicationDeploymentJob"
	const db = "DatabaseStartJob"
	deployment := create(deploy, "dockerimage", 0)
	run(app, "foreign", deployment, 2, "failed")
	run(db, "wrong operation", deployment, 0, "failed")
	check(deployment, 0, "queued", "", "", false)
	jobID := run(app, "first", deployment, 0, "finished")
	run(app, "duplicate delivery", deployment, 0, "finished")
	check(deployment, jobID, "finished", "", "ApplicationConfigurationChanged", true)

	cancelled := create(deploy, "build-server", 0)
	if _, err := conn.Exec(ctx, `UPDATE jobplans_requests SET status='cancelled-by-user', current_process_id=999 WHERE id=$1`, cancelled); err != nil {
		t.Fatal(err)
	}
	run(app, "cancelled", cancelled, 0, "finished")
	check(cancelled, 0, "cancelled-by-user", "", "", false)

	const cleanup = "CancelSupersededDeploymentJob"
	if _, err := conn.Exec(ctx, `INSERT INTO jobplans_helpers(request_id,team_id,server_uuid,present,cleanup_error) VALUES
		($1,0,'goldenbuildserver0000001',true,true),
		($1,0,'goldenserver000000000001',true,false),
		($1,0,'another-server',true,false),
		($1,1,'goldenserver000000000001',true,false)`, cancelled); err != nil {
		t.Fatal(err)
	}
	run(cleanup, "foreign cleanup", cancelled, 1, "failed")
	jobID = run(cleanup, "cleanup", cancelled, 0, "finished")
	run(cleanup, "redelivery", cancelled, 0, "finished")
	check(cancelled, jobID, "cancelled-by-user", "Deployment container stopped.", "queue_next_deployment", false)
	var isolated bool
	err = conn.QueryRow(ctx, `SELECT r.current_process_id IS NULL AND
		bool_and(h.present = (h.team_id <> 0 OR h.server_uuid <> 'goldenserver000000000001'))
		FROM jobplans_requests r JOIN jobplans_helpers h ON r.id=h.request_id
		WHERE r.id=$1 GROUP BY r.id`, cancelled).Scan(&isolated)
	if err != nil || !isolated {
		t.Fatalf("helper cleanup failed to release the PID or touched unrelated inventory: %v", err)
	}

	railpack := create(deploy, "railpack", 0)
	if _, err := conn.Exec(ctx, `UPDATE jobplans_requests SET status='cancelled-by-user' WHERE id=$1`, railpack); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO jobplans_helpers(request_id,team_id,server_uuid,present)
		VALUES($1,0,'goldenserver000000000001',true)`, railpack); err != nil {
		t.Fatal(err)
	}
	run(cleanup, "railpack", railpack, 0, "finished")
	var released bool
	if err := conn.QueryRow(ctx, `SELECT builder_check AND NOT present FROM jobplans_helpers WHERE request_id=$1`, railpack).Scan(&released); err != nil || !released {
		t.Fatalf("Railpack builder cleanup missing: %v", err)
	}

	failure := create(deploy, "build-server-pre-deployment-fails", 0)
	jobID = run(app, "failure", failure, 0, "finished")
	check(failure, jobID, "failed", "Deployment failed.", "", true)

	closed := create(start, "redis", 0)
	if _, err := conn.Exec(ctx, `UPDATE jobplans_requests SET status='closed' WHERE id=$1`, closed); err != nil {
		t.Fatal(err)
	}
	run(db, "closed", closed, 0, "finished")
	check(closed, 0, "closed", "", "DatabaseStatusChanged", false)

	first := create(start, "postgresql", 0)
	latest := create(start, "postgresql-ssl", 0)
	create(start, "postgresql", 2)
	jobID = run(db, "stale", first, 0, "finished")
	check(first, jobID, "error", "Skipped: a newer start of this database was requested.", "DatabaseStatusChanged", false)
	jobID = run(db, "latest", latest, 0, "finished")
	check(latest, jobID, "finished", "", "DatabaseStatusChanged", true)

	// Hold an uncommitted start while a later request arrives on another connection.
	pending := create(start, "postgresql", 0)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	payload := json.RawMessage(fmt.Sprintf(`{"team_id":0,"request_id":%d}`, pending))
	if err := DatabaseStartJob(ctx, tx, payload); err != nil {
		t.Fatal(err)
	}
	var concurrent int64
	if err := q.Install(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		concurrent, err = CreateRequest(ctx, tx, 0, start, "postgresql")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	jobID = run(db, "overlap", concurrent, 0, "finished")
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	check(concurrent, jobID, "error", "Skipped: another start of this database is still running.", "DatabaseStatusChanged", false)
	check(pending, 0, "queued", "", "", false)
	jobID = run(db, "recovered", pending, 0, "finished")
	check(pending, jobID, "finished", "", "DatabaseStatusChanged", true)
}
