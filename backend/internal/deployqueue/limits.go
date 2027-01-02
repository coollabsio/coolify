package deployqueue

import (
	"context"
	"log"
	"math/rand/v2"
	"slices"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

// queuable is next_queuable(). Each deployment holds one build slot of the
// server that builds it until startDeployPhase (deploy_started_at): its own
// server, or the least busy build server of the team, which it gets as
// build_server_id in changes. The caller holds the row locks and saves the changes.
func queuable(u *apiwrite.Unit, deployment *models.ApplicationDeploymentQueue, changes *apiwrite.Map) (bool, error) {
	running, err := models.Exists[models.ApplicationDeploymentQueue](u.Ctx, "application_id=$1 AND pull_request_id=$2 AND status='in_progress'", deployment.ApplicationID, deployment.PullRequestID)
	if err != nil || running {
		return false, err
	}
	server := serverOf(deployment)
	app, err := models.First[models.Application](u.Ctx, "", "id=$1 AND EXISTS(SELECT 1 FROM servers WHERE id=$2 AND deleted_at IS NULL)", apiwrite.Int(deployment.ApplicationID), server)
	if err != nil || app == nil {
		return false, err
	}
	builders, err := BuildServers(u, app, server)
	if err != nil {
		return false, err
	}
	own := len(builders) == 0
	if own {
		builders = []int64{server}
	} else if _, err := u.Tx.ExecContext(u.Ctx, "SELECT id FROM servers WHERE id=ANY($1) ORDER BY id FOR UPDATE", builders); err != nil {
		// Deployments of other servers can take the same build slots.
		return false, err
	}
	free, err := leastBusy(u, builders)
	if err != nil || free == nil {
		return false, err
	}
	if !own {
		changes.Set("build_server_id", *free)
	}
	return true, nil
}

// serverOf is 0 without a server.
func serverOf(deployment *models.ApplicationDeploymentQueue) int64 {
	if deployment.ServerID == nil {
		return 0
	}
	return *deployment.ServerID
}

// leastBusy finds the server with the fewest running builds, at random among
// equals. The result is nil when no server has a free slot.
func leastBusy(u *apiwrite.Unit, servers []int64) (*int64, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT * FROM (SELECT t.server_id,t.concurrent_builds,(SELECT count(*) FROM application_deployment_queues q WHERE q.status='in_progress' AND q.deploy_started_at IS NULL
 AND (q.build_server_id=t.server_id OR q.server_id=t.server_id AND q.build_server_id IS NULL)) AS builds FROM server_settings t WHERE t.server_id=ANY($1)) s WHERE builds<concurrent_builds`, servers)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var best []int64
	var least int64
	for rows.Next() {
		var id, slots, builds int64
		if err := rows.Scan(&id, &slots, &builds); err != nil {
			return nil, err
		}
		if len(best) == 0 || builds < least {
			best, least = nil, builds
		}
		if builds == least {
			best = append(best, id)
		}
	}
	if err := rows.Err(); err != nil || len(best) == 0 {
		return nil, err
	}
	return &best[rand.IntN(len(best))], nil
}

// BuildServers is Application::buildServerCandidates(): the build servers that
// can build a deployment on server. It is empty when the deployment builds there,
// or when server is an additional server that pulls the image.
func BuildServers(u *apiwrite.Unit, app *models.Application, server int64) ([]int64, error) {
	return buildServers(u, app, server, true)
}

func buildsOnServer(pack string) bool {
	return !slices.Contains([]string{"dockerimage", "dockercompose"}, pack)
}

// buildServers also finds the servers that cannot build now when reachable is false.
func buildServers(u *apiwrite.Unit, app *models.Application, server int64, reachable bool) ([]int64, error) {
	if !buildsOnServer(app.BuildPack) {
		return nil, nil
	}
	if phpvalue.OrEmpty(app.DockerRegistryImageName) != "" {
		pulls, err := u.Exists("additional_destinations d JOIN servers s ON s.id=d.server_id AND s.deleted_at IS NULL WHERE d.application_id=$1 AND d.server_id=$2", app.ID, server)
		if err != nil || pulls {
			return nil, err
		}
	}
	enabled, err := buildServerEnabled(u, app)
	if err != nil {
		return nil, err
	}
	return teamBuildServers(u, app.EnvironmentID, server, enabled, reachable)
}

func buildServerEnabled(u *apiwrite.Unit, app *models.Application) (bool, error) {
	return models.Exists[models.ApplicationSetting](u.Ctx, "application_id=$1 AND is_build_server_enabled", app.ID)
}

// teamBuildServers finds the build servers for a deployment on server that builds. enabled is the setting of the application.
func teamBuildServers(u *apiwrite.Unit, environment any, server int64, enabled, reachable bool) ([]int64, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT s.id FROM servers s JOIN server_settings t ON t.server_id=s.id
 WHERE s.deleted_at IS NULL AND s.id<>$2 AND s.team_id=(SELECT p.team_id FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1)
 AND (t.is_reachable AND t.is_usable OR NOT $4) AND NOT t.is_swarm_worker AND NOT t.force_disabled AND (t.server_role='build' OR t.server_role IS NULL AND t.is_build_server)
 AND NOT EXISTS(SELECT 1 FROM github_runner_configs c WHERE c.server_id=s.id AND c.is_enabled AND c.is_dedicated)
 AND ($3 OR EXISTS(SELECT 1 FROM server_settings WHERE server_id=$2 AND server_role='deployment')) ORDER BY s.id`, environment, server, enabled, reachable)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

type superseded struct {
	queued, building []*models.ApplicationDeploymentQueue
}

// cancelSuperseded cancels the older deployments that a new one replaces: of the
// same application, pull request and server. A webhook deployment replaces
// webhook deployments as the application settings allow. An API or MCP deployment
// also replaces API and MCP deployments, but only as its caller asks. A running
// deployment stops only before it starts to replace containers.
func cancelSuperseded(u *apiwrite.Unit, deployment *models.ApplicationDeploymentQueue, asked Cancel) (old superseded, err error) {
	if deployment.Rollback || deployment.RestartOnly {
		return old, nil
	}
	mode, sources := CancelNone, sqltext.SQL("is_webhook")
	switch {
	case deployment.IsWebhook:
		settings, err := models.List[models.ApplicationSetting](u.Ctx, "id", "application_id=$1", apiwrite.Int(deployment.ApplicationID))
		if err != nil {
			return old, err
		}
		if len(settings) > 0 && settings[0].IsAutoCancelBuildingDeploymentsEnabled {
			mode = CancelBuilding
		} else if len(settings) > 0 && settings[0].IsAutoCancelQueuedDeploymentsEnabled {
			mode = CancelQueued
		}
	case deployment.IsAPI || deployment.IsMCP:
		mode, sources = asked, "(is_webhook OR is_api OR is_mcp)"
	}
	statuses := sqltext.SQL("status='queued'")
	switch mode {
	case "", CancelNone:
		return old, nil
	case CancelBuilding:
		statuses = "(status='queued' OR status='in_progress' AND deploy_started_at IS NULL)"
	}
	found, err := models.List[models.ApplicationDeploymentQueue](u.Ctx, "id", "application_id=$1 AND pull_request_id=$2 AND server_id=$3 AND id<>$4 AND "+sources+" AND NOT rollback AND NOT restart_only AND "+statuses,
		deployment.ApplicationID, deployment.PullRequestID, deployment.ServerID, deployment.ID)
	if err != nil {
		return old, err
	}
	for _, d := range found {
		// A build that starts to deploy at the same moment is never cancelled.
		result, err := u.Tx.ExecContext(u.Ctx, "UPDATE application_deployment_queues SET status=$3,finished_at=$4,updated_at=$4 WHERE id=$1 AND status=$2 AND deploy_started_at IS NULL",
			d.ID, d.Status, Cancelled, stamp(u.Now()))
		if err != nil {
			return old, err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			if err != nil {
				return old, err
			}
			continue
		}
		if d.Status == InProgress {
			old.building = append(old.building, d)
		} else {
			old.queued = append(old.queued, d)
		}
	}
	return old, nil
}

// report writes the reason to the logs of the cancelled deployments and stops
// their builds on the queue.
func (s superseded) report(u *apiwrite.Unit, app *models.Application, by, commit string) error {
	for _, d := range append(slices.Clone(s.queued), s.building...) {
		if err := LogOf(d).Add(u, Entry{Text: "Deployment cancelled: the newer deployment " + by + " (commit " + commit + ") replaces it.", Error: true}); err != nil {
			return err
		}
		if err := SyncGithub(u, d); err != nil {
			return err
		}
	}
	if len(s.building) == 0 {
		return nil
	}
	team, err := teamOf(u, app.EnvironmentID)
	if err != nil {
		return err
	}
	for _, d := range s.building {
		u.AfterCommit(func(ctx context.Context) error {
			if u.Queue != nil && u.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\CancelSupersededDeploymentJob`, Args: handoff.Args{"deployment": handoff.Model("ApplicationDeploymentQueue", d.ID), "teamId": team}}) == nil {
				return nil
			}
			log.Print("cannot queue the cleanup of a superseded deployment")
			return u.InTx(ctx, func(u *apiwrite.Unit) error { return Advance(u, app, d.ServerID) })
		})
	}
	return nil
}
