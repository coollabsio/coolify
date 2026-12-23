package jobplans

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

const (
	superseded = "Skipped: a newer start of this database was requested."
	busy       = "Skipped: another start of this database is still running."
)

// Install is called by the isolated queue installer. Persist only the outcome,
// never the command transcripts, which can contain synthetic credentials.
func Install(ctx context.Context, tx pgx.Tx) error {
	var isolated bool
	if err := tx.QueryRow(ctx, `SELECT current_database()='coolify_testing' AND current_schema() ~ '^job_pilot_[0-9a-f]{16}$'`).Scan(&isolated); err != nil || !isolated {
		return errors.New("expected an isolated job schema")
	}
	_, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS jobplans_requests (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		team_id bigint NOT NULL CHECK (team_id >= 0),
		operation text NOT NULL CHECK (operation IN ('application.deploy','database.start')),
		fixture text NOT NULL,
		resource_uuid text NOT NULL,
		status text NOT NULL DEFAULT 'queued',
		job_id bigint,
		current_process_id bigint,
		message text,
		event text,
		call_count integer NOT NULL DEFAULT 0,
		file_count integer NOT NULL DEFAULT 0,
		http_count integer NOT NULL DEFAULT 0,
		completed_at timestamptz
	);
	CREATE TABLE IF NOT EXISTS jobplans_helpers (
		request_id bigint NOT NULL REFERENCES jobplans_requests(id),
		team_id bigint NOT NULL,
		server_uuid text NOT NULL,
		present boolean NOT NULL,
		cleanup_error boolean NOT NULL DEFAULT false,
		builder_check boolean NOT NULL DEFAULT false,
		PRIMARY KEY(request_id,team_id,server_uuid)
	)`)
	return err
}

// CreateRequest binds the synthetic resource to the team before enqueueing.
// A worker accepts only the resulting request ID and its team ID.
func CreateRequest(ctx context.Context, tx pgx.Tx, teamID int64, operation, fixture string) (int64, error) {
	c, err := load(operation)
	if err != nil {
		return 0, err
	}
	_, uuid, err := c.find(fixture)
	if err != nil {
		return 0, err
	}
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO jobplans_requests(team_id,operation,fixture,resource_uuid)
		VALUES($1,$2,$3,$4) RETURNING id`, teamID, operation, fixture, uuid).Scan(&id)
	return id, err
}

func ApplicationDeploymentJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return handle(ctx, tx, deploy, payload)
}

func DatabaseStartJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return handle(ctx, tx, start, payload)
}

type request struct {
	ID   int64  `json:"request_id"`
	Team *int64 `json:"team_id"`
}

func decode(payload json.RawMessage) (request, error) {
	var req request
	if jsonv2.Unmarshal(payload, &req, jsonv2.RejectUnknownMembers(true)) != nil || req.ID < 1 || req.Team == nil || *req.Team < 0 {
		return req, errors.New("invalid plan request")
	}
	return req, nil
}

func handle(ctx context.Context, tx pgx.Tx, operation string, payload json.RawMessage) error {
	req, err := decode(payload)
	if err != nil {
		return err
	}
	var fixture, uuid, status string
	if err := tx.QueryRow(ctx, `SELECT fixture,resource_uuid,status FROM jobplans_requests
		WHERE id=$1 AND team_id=$2 AND operation=$3 FOR UPDATE`, req.ID, *req.Team, operation).Scan(&fixture, &uuid, &status); err != nil {
		return err
	}
	// The PHP deployer can resume an in-progress job. The database starter
	// only accepts a queued activity. Neither can overwrite cancellation.
	if status != "queued" && !(operation == deploy && status == "in_progress") {
		// PHP still signals that the caller can refresh the activity.
		if operation == start {
			_, err = tx.Exec(ctx, `UPDATE jobplans_requests SET event='DatabaseStatusChanged'
				WHERE id=$1 AND team_id=$2 AND event IS NULL`, req.ID, *req.Team)
		}
		return err
	}

	var result outcome
	if operation == start {
		reason, err := skipStart(ctx, tx, *req.Team, req.ID, uuid)
		if err != nil {
			return err
		}
		if reason != "" {
			result = outcome{status: "error", message: reason}
		}
	}
	if result.status == "" {
		c, err := load(operation)
		if err != nil {
			return err
		}
		result, err = c.run(fixture, uuid)
		if err != nil {
			return err
		}
	}

	// Capture the expected status notification without contacting a broker.
	var event string
	if operation == start {
		event = "DatabaseStatusChanged"
	} else if result.status == "finished" {
		event = "ApplicationConfigurationChanged"
	}
	_, err = tx.Exec(ctx, `UPDATE jobplans_requests SET job_id=$1, status=$2, message=NULLIF($3,''), event=NULLIF($4,''),
		call_count=$5, file_count=$6, http_count=$7, completed_at=clock_timestamp()
		WHERE id=$8 AND team_id=$9 AND operation=$10`,
		jobqueue.JobID(ctx), result.status, result.message, event, result.calls, result.files, result.requests,
		req.ID, *req.Team, operation)
	return err
}

func skipStart(ctx context.Context, tx pgx.Tx, team, id int64, uuid string) (string, error) {
	var newer bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM jobplans_requests
		WHERE operation='database.start' AND team_id=$1 AND resource_uuid=$2 AND id>$3
		AND status IN ('queued','in_progress','finished'))`, team, uuid, id).Scan(&newer); err != nil {
		return "", err
	}
	if newer {
		return superseded, nil
	}
	// Release the per-resource lock automatically on commit or rollback.
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended(
		current_schema() || ':' || $1::bigint::text || ':' || $2::text, 0))`, team, uuid).Scan(&locked); err != nil {
		return "", err
	}
	if !locked {
		return busy, nil
	}
	return "", nil
}
