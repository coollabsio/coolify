// Package jobbackupops replays recorded archive, replica and recovery results.
// All mutable state belongs to the queue's disposable schema. No paths,
// credentials or commands are accepted from the queued job.
package jobbackupops

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"time"

	"app/internal/jobcleanup"
	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func Install(ctx context.Context, tx pgx.Tx) error {
	var safe bool
	if err := tx.QueryRow(ctx, `SELECT current_database()='coolify_testing' AND current_schema() ~ '^job_pilot_[0-9a-f]{16}$' AND cardinality(current_schemas(false))=1`).Scan(&safe); err != nil || !safe {
		return errors.New("expected isolated backup fixture")
	}
	_, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS jobbackupops_schedules(
   kind text NOT NULL CHECK(kind IN ('database','volume')),
   id bigint NOT NULL CHECK(id>0), team_id bigint NOT NULL CHECK(team_id>=0),
   fixture jsonb NOT NULL,
   PRIMARY KEY(kind,id,team_id)
 );
 CREATE TABLE IF NOT EXISTS jobbackupops_runs(
   kind text NOT NULL, backup_id bigint NOT NULL, team_id bigint NOT NULL,
   occurrence text, job_id bigint PRIMARY KEY, completed_at timestamptz NOT NULL,
   outcome jsonb NOT NULL,
   FOREIGN KEY (kind,backup_id,team_id) REFERENCES jobbackupops_schedules(kind,id,team_id),
   UNIQUE(kind,backup_id,team_id,occurrence)
 )`)
	return err
}

type request struct {
	Team       *int64  `json:"team_id"`
	Backup     int64   `json:"backup_id"`
	Occurrence *string `json:"occurrence_uuid"`
	Execution  int64   `json:"execution_id"`
}

type fixture struct {
	jobcleanup.Schedule
	LastID        int64              `json:"last_id"`
	Timeout       int                `json:"timeout"`
	Stopped       bool               `json:"stopped"`
	Undetermined  bool               `json:"undetermined_databases"`
	Instance      bool               `json:"instance_database"`
	Deploying     bool               `json:"deploying"`
	Busy          bool               `json:"operation_in_progress"`
	Incident      bool               `json:"incident"`
	Archives      []archive          `json:"archives"`
	Pending       map[int64]recovery `json:"pending"`
	RestartError  string             `json:"restart_error"`
	RestartExit   int                `json:"restart_exit"`
	MissingServer bool               `json:"missing_server"`
	CleanupErrors map[int64]string   `json:"cleanup_errors"`
}

// One recorded dump per selected database, or one tar archive for a volume.
// Elapsed seconds are cumulative from the start of the entire run.
type archive struct {
	Complete    bool      `json:"archive_complete"`
	Multipart   bool      `json:"multipart_in_progress"`
	ObjectSizes []int64   `json:"observed_sizes"`
	Database    string    `json:"database_name"`
	Bytes       int64     `json:"size"`
	Exit        int       `json:"exit_code"`
	Elapsed     int       `json:"elapsed"`
	StopPending bool      `json:"stop_recovery_pending"`
	Replicas    []replica `json:"replicas"`
}

type replica struct {
	Store      int64 `json:"storage_id"`
	Streamable bool  `json:"streamable"`
	Uploaded   bool  `json:"uploaded"`
}

type recovery struct {
	Restart   bool       `json:"stop_recovery_pending"`
	Partial   []int64    `json:"partial_uploads"`
	Last      *time.Time `json:"recovery_last_attempt_at"`
	Category  string     `json:"recovery_error"`
	Attention bool       `json:"recovery_needs_attention"`
}

type result struct {
	Status     string   `json:"status"`
	Events     []string `json:"events"`
	Executions []int64  `json:"execution_ids"`
}

func DatabaseBackupJob(ctx context.Context, tx pgx.Tx, data json.RawMessage) error {
	return handle(ctx, tx, data, "database", false)
}
func VolumeBackupJob(ctx context.Context, tx pgx.Tx, data json.RawMessage) error {
	return handle(ctx, tx, data, "volume", false)
}
func VolumeBackupRecoveryJob(ctx context.Context, tx pgx.Tx, data json.RawMessage) error {
	return handle(ctx, tx, data, "volume", true)
}

func handle(ctx context.Context, tx pgx.Tx, data json.RawMessage, kind string, recovering bool) error {
	var r request
	now, id := jobqueue.Now(ctx), jobqueue.JobID(ctx)
	if id == 0 || now.IsZero() || jsonv2.Unmarshal(data, &r, jsonv2.RejectUnknownMembers(true)) != nil ||
		r.Team == nil || *r.Team < 0 || r.Backup <= 0 ||
		(recovering && (r.Execution <= 0 || r.Occurrence != nil)) ||
		(!recovering && r.Execution != 0) ||
		(r.Occurrence != nil && (*r.Occurrence == "" || len(*r.Occurrence) > 255)) {
		return errors.New("invalid backup request")
	}
	var f fixture
	if err := tx.QueryRow(ctx, `SELECT fixture FROM jobbackupops_schedules WHERE kind=$1 AND id=$2 AND team_id=$3 FOR UPDATE`, kind, r.Backup, *r.Team).Scan(&f); err != nil {
		return err
	}
	claim, err := tx.Exec(ctx, `INSERT INTO jobbackupops_runs(kind,backup_id,team_id,occurrence,job_id,completed_at,outcome) VALUES ($1,$2,$3,$4,$5,$6,'{}') ON CONFLICT DO NOTHING`, kind, r.Backup, *r.Team, r.Occurrence, id, now)
	if err != nil || claim.RowsAffected() == 0 {
		return err
	}
	var out result
	switch {
	case recovering:
		out = f.recover(r.Execution, now)
	case r.Occurrence != nil && !f.Enabled:
		out.Status = "disabled"
	default:
		out, err = f.backup(kind == "volume", now)
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE jobbackupops_schedules SET fixture=$1 WHERE kind=$2 AND id=$3 AND team_id=$4`, f, kind, r.Backup, *r.Team)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE jobbackupops_runs SET outcome=$1 WHERE job_id=$2`, out, id)
	return err
}
