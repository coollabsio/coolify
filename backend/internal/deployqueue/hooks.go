package deployqueue

import (
	"context"
	"log"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/models"
)

const kind = "application_deployment_queue"

// The values of ApplicationDeploymentStatus.
const (
	Queued     = "queued"
	InProgress = "in_progress"
	Finished   = "finished"
	Failed     = "failed"
	Cancelled  = "cancelled-by-user"
)

func init() {
	for _, field := range []string{"configuration_snapshot", "configuration_diff"} {
		apiwrite.RegisterMutator(kind, field, encryptedArray)
	}
	apiwrite.RegisterHook(kind, "saving", func(u *apiwrite.Unit, d *apiwrite.Record) error {
		status := d.Raw("status")
		if status == d.Original("status") || d.Raw("finished_at") != nil {
			return nil
		}
		switch status {
		case Finished, Failed, Cancelled:
			return d.Set("finished_at", u.Now())
		}
		return nil
	})
	apiwrite.RegisterHook(kind, "created", func(u *apiwrite.Unit, rec *apiwrite.Record) error {
		d, err := models.Of[models.ApplicationDeploymentQueue](rec)
		if err != nil {
			return err
		}
		broadcastStatus(u, d)
		if !u.HasActor() || !d.Rollback {
			return nil
		}
		source := "ui"
		if d.IsMCP {
			source = "mcp"
		} else if d.IsAPI {
			source = "api"
		}
		return auditDeployment(u, d, source+".application.rollback", "commit", d.Commit)
	})
	apiwrite.RegisterHook(kind, "updated", func(u *apiwrite.Unit, rec *apiwrite.Record) error {
		if !slices.Contains(rec.Changed, "status") {
			return nil
		}
		d, err := models.Of[models.ApplicationDeploymentQueue](rec)
		if err != nil {
			return err
		}
		broadcastStatus(u, d)
		if err := SyncGithub(u, d); err != nil {
			return err
		}
		// The API and MCP cancel paths fire no model event and record their own audit event.
		if !u.HasActor() || d.Status != Cancelled {
			return nil
		}
		return auditDeployment(u, d, "ui.deployment.cancelled")
	})
}

func encryptedArray(u *apiwrite.Unit, _ *apiwrite.Record, value any) (any, error) {
	if value == nil {
		return nil, nil
	}
	raw, err := apiwrite.Encode(value)
	return u.Crypt.EncryptString(string(raw)), err
}

func auditDeployment(u *apiwrite.Unit, d *models.ApplicationDeploymentQueue, event string, more ...any) error {
	context := apiwrite.M("team_id", nil, "application_uuid", nil, "application_name", nil, "deployment_uuid", d.DeploymentUUID)
	apps, err := models.List[models.Application](u.Ctx, "id", "id=$1", d.ApplicationID)
	if err != nil {
		return err
	}
	if len(apps) > 0 {
		team, err := teamOf(u, apps[0].EnvironmentID)
		if err != nil {
			return err
		}
		context.Set("team_id", team)
		context.Set("application_uuid", apps[0].UUID)
		context.Set("application_name", apps[0].Name)
	}
	for i := 0; i+1 < len(more); i += 2 {
		context.Set(more[i].(string), more[i+1])
	}
	return u.Audit(event, context)
}

func teamOf(u *apiwrite.Unit, environment any) (team int64, err error) {
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT p.team_id FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", environment).Scan(&team)
	return team, err
}

// broadcastStatus is broadcastStatusChanged().
func broadcastStatus(u *apiwrite.Unit, d *models.ApplicationDeploymentQueue) {
	var team int64
	if u.Tx.QueryRowContext(u.Ctx, `SELECT p.team_id FROM applications a JOIN environments e ON e.id=a.environment_id JOIN projects p ON p.id=e.project_id
 WHERE a.id=$1::bigint AND a.deleted_at IS NULL`, apiwrite.Int(d.ApplicationID)).Scan(&team) == nil {
		hint(u, `App\Events\DeploymentQueueChanged`, handoff.Args{"teamId": team})
	}
	hint(u, `App\Events\DeploymentLogUpdated`, handoff.Args{"deploymentUuid": d.DeploymentUUID})
}

// hint sends a live update of open pages. A failure never stops the deployment.
func hint(u *apiwrite.Unit, event string, args handoff.Args) {
	u.AfterCommit(func(ctx context.Context) error {
		if u.Queue == nil || u.Queue.Push(ctx, handoff.Job{Class: event, Args: args}) != nil {
			log.Print("cannot broadcast a deployment update")
		}
		return nil
	})
}

// logHint is broadcastLogUpdated(): at most one event per second and deployment.
func logHint(u *apiwrite.Unit, uuid string) {
	u.AfterCommit(func(ctx context.Context) error {
		if u.Queue == nil || u.Effects == nil || u.Effects.Redis == nil {
			return nil
		}
		added, err := u.Effects.Redis.SetNX(ctx, u.Effects.Prefix+"deployment-log-broadcast:"+uuid, 1, time.Second).Result()
		if err == nil && added {
			err = u.Queue.Push(ctx, handoff.Job{Class: `App\Events\DeploymentLogUpdated`, Args: handoff.Args{"deploymentUuid": uuid}})
		}
		if err != nil {
			log.Print("cannot broadcast a deployment update")
		}
		return nil
	})
}

// SyncGithub is SyncGithubDeploymentJob::dispatchFor(): it reports the status to
// GitHub when the GitHub App of the application can write deployments. Call it
// after an update that fires no model event.
func SyncGithub(u *apiwrite.Unit, d *models.ApplicationDeploymentQueue) error {
	if !apiwrite.Blank(phpvalue.OrEmpty(d.ParentDeploymentUUID)) {
		return nil
	}
	syncs, err := u.Exists(`applications a JOIN github_apps g ON g.id=a.source_id AND a.source_type='App\Models\GithubApp'
 WHERE a.id=$1::bigint AND NOT g.is_public AND g.deployments='write'`, apiwrite.Int(d.ApplicationID))
	if err != nil || !syncs {
		return err
	}
	u.AfterCommit(func(ctx context.Context) error {
		// The next status change sends the current status again.
		if u.Queue == nil || u.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\SyncGithubDeploymentJob`, Args: handoff.Args{"deploymentQueueId": d.ID}}) != nil {
			log.Print("cannot queue the GitHub deployment sync")
		}
		return nil
	})
	return nil
}
