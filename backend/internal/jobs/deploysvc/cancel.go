package deploysvc

import (
	"context"
	"encoding/json"
	"log"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/live"
	"app/models"
)

func init() {
	live.Register("CancelSupersededDeploymentJob", cancelSuperseded)
}

func cancelSuperseded(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Deployment handoff.ModelRef
		TeamID     int64
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	var app *models.Application
	var server *int64
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		deployment, err := models.Load[models.ApplicationDeploymentQueue](u.Ctx, "id=$1", args.Deployment.ID)
		if err != nil {
			return err
		}
		if deployment == nil {
			return live.ErrMissingModel
		}
		server = deployment.ServerID
		if app, err = deployqueue.Application(u, deployment, false); err != nil {
			return err
		}
		return deployqueue.CleanUpCancelled(u, deployment, args.TeamID)
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == live.ErrMissingModel {
		return err
	}
	if err != nil {
		// A helper that stays must not stop the queue.
		log.Printf("cannot clean up the superseded deployment %d", args.Deployment.ID)
	}
	if app == nil {
		return nil
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error { return deployqueue.Advance(u, app, server) })
}
