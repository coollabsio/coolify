// Package deploy registers the deployment job of applications. internal/deploy runs the deployment.
package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"app/internal/deploy"
	"app/internal/live"
)

// margin lets a deployment that took too long record its failure before the worker ends it.
const margin = 5 * time.Minute

func init() {
	live.Register("ApplicationDeploymentJob", run, live.Options{Tries: 1, Limits: limits, Failed: failed})
}

func deploymentID(raw json.RawMessage) (int64, error) {
	var args struct {
		ID int64 `json:"application_deployment_queue_id"`
	}
	err := json.Unmarshal(raw, &args)
	return args.ID, err
}

func run(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	id, err := deploymentID(raw)
	if err != nil {
		return err
	}
	// Horizon stores its job when it reserves it. The checks for deployments without a worker read the ID.
	if _, err := d.DB.ExecContext(ctx, "UPDATE application_deployment_queues SET horizon_job_id=$2,updated_at=$3 WHERE id=$1", id, live.ID(ctx), d.Now().UTC().Format(time.DateTime)); err != nil {
		return err
	}
	return deploy.Run(ctx, d, id)
}

// limits reads the timeout of the server. A missing row gets the default, and the job then reports what is missing.
func limits(ctx context.Context, d *live.Deps, raw json.RawMessage) (timeout, lock time.Duration, err error) {
	id, err := deploymentID(raw)
	if err != nil {
		return 0, 0, err
	}
	seconds := int64(3600)
	err = d.DB.QueryRowContext(ctx, `SELECT COALESCE((SELECT t.dynamic_timeout FROM application_deployment_queues q JOIN server_settings t ON t.server_id=q.server_id WHERE q.id=$1),3600)`, id).Scan(&seconds)
	return time.Duration(seconds)*time.Second + margin, 0, err
}

func failed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	if errors.As(cause, new(*deploy.Failed)) || errors.Is(cause, live.ErrMissingModel) {
		return nil
	}
	id, err := deploymentID(raw)
	if err != nil {
		return err
	}
	if err := deploy.Died(ctx, d, id, cause); !errors.Is(err, live.ErrMissingModel) {
		return err
	}
	return nil // The application was deleted, with its deployments.
}
