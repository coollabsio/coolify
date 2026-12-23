package jobbackupops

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

func TestQueuedBackups(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var id [8]byte
	rand.Read(id[:])
	schema := fmt.Sprintf("job_pilot_%x", id)
	const db = "DatabaseBackupJob"
	const vol = "VolumeBackupJob"
	const recoveryJob = "VolumeBackupRecoveryJob"
	q, err := jobqueue.Open(ctx, dsn, schema, map[string]jobqueue.Handler{db: DatabaseBackupJob, vol: VolumeBackupJob, recoveryJob: VolumeBackupRecoveryJob})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	quoted := pgx.Identifier{schema}.Sanitize()
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.Install(ctx, Install); err != nil {
		t.Fatal(err)
	}
	defer exec("DROP SCHEMA " + quoted + " CASCADE")
	exec("SET search_path TO " + quoted)
	exec(`INSERT INTO jobbackupops_schedules(kind,id,team_id,fixture) VALUES
 ('database',9,0,'{"enabled":false,"save_s3":true,"archives":[{"database_name":"books","size":23}]}'),
 ('volume',9,0,'{"enabled":true,"save_s3":true,"disable_local_backup":true,
 "archives":[{"size":12,"replicas":[{"storage_id":7,"uploaded":true},{"storage_id":8}]}],
 "cleanup_errors":{"8":"NoSuchBucket"}}'),
 ('database',8,1,'{"enabled":true,"archives":[{"size":33}]}')`)
	run := func(kind, key, payload, want string) {
		t.Helper()
		job, err := q.Enqueue(ctx, jobqueue.Job{Kind: kind, Key: key, AvailableAt: tick, Payload: json.RawMessage(payload)})
		if err != nil {
			t.Fatal(err)
		}
		result, err := q.Work(ctx, tick)
		if err != nil || result.ID != job.ID || result.State != want {
			t.Fatalf("%s: %+v %v", key, result, err)
		}
	}
	run(db, "foreign", `{"team_id":0,"backup_id":8}`, "failed")
	run(db, "missing-team", `{"backup_id":9}`, "failed")
	run(db, "disabled", `{"team_id":0,"backup_id":9,"occurrence_uuid":"one"}`, "finished")
	run(db, "manual", `{"team_id":0,"backup_id":9}`, "finished")
	run(vol, "schedule", `{"team_id":0,"backup_id":9,"occurrence_uuid":"one"}`, "finished")
	run(vol, "duplicate", `{"team_id":0,"backup_id":9,"occurrence_uuid":"one"}`, "finished")
	run(recoveryJob, "foreign-recovery", `{"team_id":1,"backup_id":9,"execution_id":1}`, "failed")
	run(recoveryJob, "recover", `{"team_id":0,"backup_id":9,"execution_id":1}`, "finished")
	run(recoveryJob, "attention", `{"team_id":0,"backup_id":9,"execution_id":1}`, "finished")
	check := func(sql string) {
		t.Helper()
		var ok bool
		if err := conn.QueryRow(ctx, sql).Scan(&ok); err != nil || !ok {
			t.Errorf("%s: %v", sql, err)
		}
	}
	check(`SELECT count(*)=5 AND count(*) FILTER(WHERE outcome->>'status'='disabled')=1 AND
 count(*) FILTER(WHERE outcome->'events' ? 'RecoveryFailed')=1 AND
 count(*) FILTER(WHERE outcome->>'status'='ignored')=1 FROM jobbackupops_runs`)
	check(`SELECT fixture #>> '{pending,1,recovery_error}'='s3_bucket' AND
 fixture #> '{executions,0,live_s3_copies}'='[7]'::jsonb AND
 fixture #>> '{executions,0,local_storage_deleted}'='false' AND
 jsonb_array_length(fixture->'executions')=1 FROM jobbackupops_schedules WHERE kind='volume'`)
	check(`SELECT fixture->>'save_s3'='false' AND fixture #>> '{executions,0,status}'='success'
 FROM jobbackupops_schedules WHERE kind='database' AND team_id=0`)
	check(`SELECT NOT (fixture ? 'executions') FROM jobbackupops_schedules WHERE team_id=1`)
}
