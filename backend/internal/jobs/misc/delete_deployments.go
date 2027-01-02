package misc

import (
	"context"
	"errors"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/stopping"
	"app/models"
)

const activeStatus = "status IN ('queued','in_progress')"

// model reads a record, also one in the trash.
func model(u *apiwrite.Unit, kind string, id int64) (*apiwrite.Record, error) {
	rec := u.New(kind)
	if err := rec.Set("id", id); err != nil {
		return nil, err
	}
	rec.Exists = true
	return rec, u.Refresh(rec)
}

// deploymentOf fails without the row.
func deploymentOf(u *apiwrite.Unit, id int64) (*models.ApplicationDeploymentQueue, error) {
	return models.FirstOrFail[models.ApplicationDeploymentQueue](u.Ctx, "", "id=$1", id)
}

// cancelDeployment marks a deployment as cancelled and logs why.
func cancelDeployment(ctx context.Context, d *live.Deps, id int64, reason string) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		deployment, err := deploymentOf(u, id)
		if err != nil {
			return err
		}
		if err := models.Update(u.Ctx, deployment, apiwrite.M("status", deployqueue.Cancelled, "finished_at", u.Now())); err != nil {
			return err
		}
		return deployqueue.LogOf(deployment).Add(u, deployqueue.Entry{Text: reason, Error: true})
	})
}

func logDeployment(ctx context.Context, d *live.Deps, id int64, text string) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		deployment, err := deploymentOf(u, id)
		if err != nil {
			return err
		}
		return deployqueue.LogOf(deployment).Add(u, deployqueue.Entry{Text: text})
	})
}

// advance starts the queued deployments that can use the build slots of the cancelled ones.
func advance(ctx context.Context, d *live.Deps, application, server int64) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		app, err := models.FirstOrFail[models.Application](models.WithTrashed(u.Ctx), "", "id=$1", application)
		if err != nil {
			return err
		}
		return deployqueue.Advance(u, app, new(server))
	})
}

// cancelDeployments ends the builds of a deleted application. Their records go with the application, and the cleanup of
// helper containers keeps a container without a record.
func cancelDeployments(ctx context.Context, d *live.Deps, t *target) error {
	team := t.cleanupTeam()
	if team == nil {
		return nil
	}
	ids, err := models.Pluck[models.ApplicationDeploymentQueue, int64](d.Write.Context(ctx), "id", "id", "application_id=$1::bigint::text AND "+activeStatus, t.ID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := cancelDeployment(ctx, d, id, "Deployment cancelled: the application was deleted."); err != nil {
			return err
		}
		if err := removeHelper(ctx, d, id, *team, t); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			warn("helper container cleanup failed for deployment %d", id)
		}
	}
	// Also for other servers of the team that wait for a build server. PHP skips the server with the id 0, the Coolify
	// host, so the deployments that wait there do not start.
	servers, err := apiwrite.Column[int64](ctx, d.DB, `SELECT id FROM servers WHERE team_id=$1 AND deleted_at IS NULL
 AND id IN (SELECT server_id FROM application_deployment_queues WHERE id=ANY($2)) ORDER BY id`, *team, ids)
	if err != nil {
		return err
	}
	for _, server := range servers {
		if err := advance(ctx, d, t.ID, server); err != nil {
			return err
		}
	}
	return nil
}

func deploymentUUID(ctx context.Context, d *live.Deps, id int64) (string, error) {
	return models.Value[models.ApplicationDeploymentQueue, string](d.Write.Context(ctx), "deployment_uuid", "id=$1", id)
}

// removeHelper is CleanupCancelledDeployment: it removes the helper container on the build server and the deployment server.
func removeHelper(ctx context.Context, d *live.Deps, deployment, team int64, t *target) error {
	uuid, err := deploymentUUID(ctx, d, deployment)
	if err != nil {
		return err
	}
	servers, err := apiwrite.Column[int64](ctx, d.DB, `SELECT s.id FROM servers s JOIN application_deployment_queues q ON s.id IN (q.build_server_id, q.server_id)
 WHERE q.id=$1 AND s.team_id=$2 AND s.deleted_at IS NULL ORDER BY s.id IS DISTINCT FROM q.build_server_id`, deployment, team)
	if err != nil {
		return err
	}
	stopped := false
	var first error
	for _, id := range servers {
		found, err := removeHelperOn(ctx, d, id, uuid, !t.trashed && t.app.BuildPack == "railpack")
		if ctx.Err() != nil {
			return ctx.Err()
		}
		stopped = stopped || found
		if first == nil {
			first = err
		}
	}
	switch {
	case stopped:
		err = logDeployment(ctx, d, deployment, "Deployment container stopped.")
	case first == nil:
		err = logDeployment(ctx, d, deployment, "Deployment container not yet started. Will be cancelled when job checks status.")
	}
	// The id of a local ssh process must not stay on a cancelled deployment.
	_, cleared := d.DB.ExecContext(ctx, `UPDATE application_deployment_queues SET current_process_id=NULL, updated_at=$2::timestamp WHERE id=$1 AND current_process_id IS NOT NULL`, deployment, stamp(d))
	return errors.Join(first, err, cleared)
}

func removeHelperOn(ctx context.Context, d *live.Deps, id int64, uuid string, railpack bool) (bool, error) {
	server, err := stopping.LoadServer(ctx, d.DB, id, false)
	if err != nil || server == nil {
		return false, err
	}
	out, err := run(ctx, d, server, false, "docker ps -a --filter name="+uuid+" --format '{{.Names}}'")
	if err != nil || out == "" {
		return false, err
	}
	if _, err := run(ctx, d, server, false, "docker rm -f "+uuid); err != nil {
		return false, err
	}
	if !railpack {
		return true, nil
	}
	// A removed helper cannot stop the Railpack builder, which keeps the memory of its builds.
	image, err := helperImage(ctx, d)
	if err != nil {
		return true, err
	}
	version, err := helperVersion(ctx, d)
	if err != nil {
		return true, err
	}
	_, err = run(ctx, d, server, true, railpackCommand(server, image+":"+version, "true"))
	return true, err
}

// cancelPreviewDeployments cancels the deployments of one pull request. PHP ignores every error of a deployment, and
// looks for the helper container only on the server of the application.
func cancelPreviewDeployments(ctx context.Context, d *live.Deps, t *target, pullRequest int64) error {
	ids, err := models.Pluck[models.ApplicationDeploymentQueue, int64](d.Write.Context(ctx), "id", "id", "application_id=$1::bigint::text AND pull_request_id=$2 AND "+activeStatus, t.ID, pullRequest)
	if err != nil || len(ids) == 0 {
		return err
	}
	for _, id := range ids {
		if err := cancelPreviewDeployment(ctx, d, t.Server, id); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			warn("cannot clean up deployment %d of a deleted preview", id)
		}
	}
	if err := advance(ctx, d, t.ID, t.Server.ID); err != nil {
		warn("cannot advance the deployment queue after deleting a preview")
	}
	return ctx.Err()
}

func cancelPreviewDeployment(ctx context.Context, d *live.Deps, s *stopping.Server, id int64) error {
	if err := cancelDeployment(ctx, d, id, "Deployment cancelled: Pull request closed."); err != nil {
		return err
	}
	uuid, err := deploymentUUID(ctx, d, id)
	if err != nil {
		return err
	}
	name := remote.Quote(uuid)
	out, err := run(ctx, d, s, false, "docker ps -a --filter name="+name+" --format '{{.Names}}'")
	if err != nil {
		return err
	}
	if out == "" {
		return logDeployment(ctx, d, id, "Helper container not yet started. Deployment will be cancelled when job checks status.")
	}
	if _, err := run(ctx, d, s, false, "docker rm -f "+name); err != nil {
		return err
	}
	return logDeployment(ctx, d, id, "Deployment container stopped.")
}
