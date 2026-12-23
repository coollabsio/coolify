package jobplans

import (
	"context"
	"encoding/json"
	"errors"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

// CancelSupersededDeploymentJob runs after admission has marked a building
// deployment cancelled. Only synthetic helper inventory can change. Clearing
// the local PID never signals a process. Capture queue_next_deployment even
// when one server reports a cleanup failure.
func CancelSupersededDeploymentJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	req, err := decode(payload)
	if err != nil {
		return err
	}
	var fixture, uuid, status string
	var complete bool
	if err := tx.QueryRow(ctx, `SELECT fixture, resource_uuid, status, completed_at IS NOT NULL
		FROM jobplans_requests WHERE id=$1 AND team_id=$2 AND operation='application.deploy' FOR UPDATE`,
		req.ID, *req.Team).Scan(&fixture, &uuid, &status, &complete); err != nil {
		return err
	}
	if status != "cancelled-by-user" || complete {
		return nil
	}
	c, err := load(deploy)
	if err != nil {
		return err
	}
	tc, owner, err := c.find(fixture)
	if err != nil || owner != uuid {
		return errors.New("cancelled resource mismatch")
	}
	app := tc.Fixture["application"].(map[string]any)
	var stopped, failed bool
	buildID := ""
	for _, role := range []string{"build_server", "server"} {
		server, _ := tc.Fixture[role].(map[string]any)
		id, _ := server["uuid"].(string)
		if id == "" || id == buildID {
			continue
		}
		buildID = id
		var cleanupErr, present bool
		err := tx.QueryRow(ctx, `SELECT cleanup_error,present FROM jobplans_helpers
			WHERE request_id=$1 AND team_id=$2 AND server_uuid=$3 FOR UPDATE`, req.ID, *req.Team, id).Scan(&cleanupErr, &present)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if cleanupErr {
			failed = true
			continue
		}
		if present {
			_, err := tx.Exec(ctx, `UPDATE jobplans_helpers SET present=false, builder_check=$4
				WHERE request_id=$1 AND team_id=$2 AND server_uuid=$3`, req.ID, *req.Team, id, app["build_pack"] == "railpack")
			if err != nil {
				return err
			}
			stopped = true
		}
	}
	message := "Deployment container not yet started. Will be cancelled when job checks status."
	if stopped {
		message = "Deployment container stopped."
	} else if failed {
		message = ""
	}
	_, err = tx.Exec(ctx, `UPDATE jobplans_requests SET current_process_id=NULL,job_id=$1,
		message=NULLIF($2,''),event='queue_next_deployment',completed_at=clock_timestamp()
		WHERE id=$3 AND team_id=$4`, jobqueue.JobID(ctx), message, req.ID, *req.Team)
	return err
}
