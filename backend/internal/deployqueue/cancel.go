package deployqueue

import (
	"log"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/dockerconf"
	"app/internal/remote"
	"app/models"
)

// MarkCancelled is the query update of the API and MCP cancel paths, which fires
// no model event. It reports false when the deployment already ended.
func MarkCancelled(u *apiwrite.Unit, deployment *models.ApplicationDeploymentQueue) (bool, error) {
	result, err := u.Tx.ExecContext(u.Ctx, `UPDATE application_deployment_queues SET status='cancelled-by-user',finished_at=$2,updated_at=$2
 WHERE id=$1 AND status IN ('queued','in_progress')`, deployment.ID, stamp(u.Now()))
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return false, err
	}
	broadcastStatus(u, deployment)
	return true, SyncGithub(u, deployment)
}

// Application is the application of a deployment. It is nil when the row is gone,
// or in the trash unless trashed is set.
func Application(u *apiwrite.Unit, deployment *models.ApplicationDeploymentQueue, trashed bool) (*apiwrite.Record, error) {
	id := apiwrite.Int(deployment.ApplicationID)
	apps, err := u.List("application", "id", "id=$1", id)
	if err != nil {
		return nil, err
	}
	if len(apps) > 0 {
		return apps[0], nil
	}
	found := false
	if trashed {
		found, err = models.Exists[models.Application](models.WithTrashed(u.Ctx), "id=$1", id)
	}
	if err != nil || !found {
		return nil, err
	}
	app := u.New("application")
	app.SetRaw("id", id)
	return app, u.Refresh(app)
}

// CleanUpCancelled is CleanupCancelledDeployment: it removes the helper container
// of a deployment and records the result in its log. Only servers of the team are
// touched. It commits the rows before each SSH command. The error is the first
// one of a server, after the rows are saved.
func CleanUpCancelled(u *apiwrite.Unit, deployment *models.ApplicationDeploymentQueue, team int64) error {
	stopped, failure := false, error(nil)
	servers, err := helperServers(u, deployment, team)
	if err != nil {
		return err
	}
	if err := u.Commit(); err != nil {
		return err
	}
	for _, id := range servers {
		removed, err := removeHelper(u, deployment, id)
		stopped = stopped || removed
		if failure == nil {
			failure = err
		}
	}
	entry := Entry{Text: "Deployment container stopped."}
	if !stopped {
		entry.Text = "Deployment container not yet started. Will be cancelled when job checks status."
	}
	if stopped || failure == nil {
		if err := LogOf(deployment).Add(u, entry); err != nil {
			return err
		}
	}
	// MarkCancelled stores the status without the model events.
	if err := models.Update(u.Ctx, deployment, apiwrite.M("status", Cancelled, "current_process_id", nil)); err != nil {
		return err
	}
	if err := u.Commit(); err != nil {
		return err
	}
	return failure
}

// helperServers finds where the helper can be. A restart creates it on the
// deployment server even when a build server was selected.
func helperServers(u *apiwrite.Unit, deployment *models.ApplicationDeploymentQueue, team int64) ([]int64, error) {
	ids := []int64{}
	for _, id := range []*int64{deployment.BuildServerID, deployment.ServerID} {
		if id == nil {
			continue
		}
		owned, err := models.Exists[models.Server](u.Ctx, "id=$1 AND team_id=$2", id, team)
		if err != nil {
			return nil, err
		}
		if owned && (len(ids) == 0 || ids[0] != *id) {
			ids = append(ids, *id)
		}
	}
	return ids, nil
}

func removeHelper(u *apiwrite.Unit, deployment *models.ApplicationDeploymentQueue, id int64) (removed bool, err error) {
	server, err := remote.LoadServer(u.Ctx, u.DB, id)
	if err != nil {
		return false, err
	}
	// The UUID is an ID of Coolify, never a text of a user.
	name := deployment.DeploymentUUID
	found, err := u.Remote.Run(u.Ctx, server, []string{"docker ps -a --filter name=" + name + " --format '{{.Names}}'"}, remote.Opts{})
	if err != nil || found.Text == "" {
		return false, err
	}
	if _, err := u.Remote.Run(u.Ctx, server, []string{"docker rm -f " + name}, remote.Opts{}); err != nil {
		return false, err
	}
	// A removed helper cannot stop the Railpack builder, which keeps the memory of its builds.
	app, err := Application(u, deployment, false)
	if err != nil || app == nil || app.Text("build_pack") != "railpack" {
		return true, err
	}
	image, err := dockerconf.HelperImage(u.Ctx, u.Tx, config.Get().Paths.Root)
	if err != nil {
		return true, err
	}
	localhost := server.ID == 0 || server.IP == "host.docker.internal"
	_, err = u.Remote.Run(u.Ctx, server, []string{dockerconf.RailpackBuilder(localhost, image, "true")}, remote.Opts{IgnoreErrors: true})
	return true, err
}

// AdvanceAfterCancel is next_after_cancel(). A failure does not undo the cancel.
func AdvanceAfterCancel(u *apiwrite.Unit, app *apiwrite.Record, server *int64) error {
	if err := Advance(u, app, server); err != nil {
		log.Print("cannot advance the deployment queue after a cancelled deployment")
		return u.Restart()
	}
	return nil
}
