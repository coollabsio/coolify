package apiwritelife

import (
	"log"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
)

// Cancel is cancel_deployment(). Applications in the trash are included, so that
// a deployment that runs during a delete can still be cancelled.
func Cancel(c *apiwrite.Call) (*apiwrite.Response, error) {
	deployment, err := c.Load("application_deployment_queue", "deployment_uuid=$1", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if deployment == nil {
		return nil, apiwrite.NotFound("Deployment")
	}
	app, err := deployqueue.Application(c.Unit, deployment, true)
	if err != nil {
		return nil, err
	}
	if app == nil {
		return nil, apiwrite.NotFound("Deployment")
	}
	var project, environment string
	var team int64
	if err := c.Tx.QueryRowContext(c.Ctx, "SELECT p.uuid,e.uuid,p.team_id FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", app.Raw("environment_id")).Scan(&project, &environment, &team); err != nil {
		return nil, err
	}
	if team != c.P.TeamID || !c.P.CanReadResource(project, environment, app.UUID()) {
		return nil, apiwrite.NotFound("Deployment")
	}
	if len(c.P.Layers) != 0 && !c.P.Allows("deploy", project, environment, app.UUID()) {
		return nil, apiwrite.Denied("")
	}
	if cancelled, err := deployqueue.MarkCancelled(c.Unit, deployment); err != nil {
		return nil, err
	} else if !cancelled {
		return nil, apiwrite.FailMessage(400, "Deployment cannot be cancelled. Current status: "+deployment.Text("status"))
	}
	var server any
	if owned, err := c.Exists("servers WHERE id=$1 AND team_id=$2 AND deleted_at IS NULL", deployment.Raw("server_id"), team); err != nil {
		return nil, err
	} else if owned {
		server = deployment.Raw("server_id")
	}
	// The deployment is cancelled now. Its container must go also when the client disconnects.
	if err := c.Detach(); err != nil {
		return nil, err
	}
	if err := deployment.Set("status", deployqueue.Cancelled); err != nil {
		return nil, err
	}
	err = deployqueue.LogOf(deployment).Add(c.Unit, deployqueue.Entry{Text: "Deployment cancelled by user via API.", Error: true})
	if err == nil {
		err = deployqueue.CleanUpCancelled(c.Unit, deployment, team)
	}
	if err != nil {
		log.Printf("cannot clean up cancelled deployment %d", deployment.ID())
		if err := c.Restart(); err != nil {
			return nil, err
		}
	}
	if err := c.Audit("api.deployment.cancelled", apiwrite.M("team_id", team, "deployment_uuid", deployment.Get("deployment_uuid"),
		"application_id", deployment.Get("application_id"), "application_uuid", app.UUID(), "server_id", deployment.Get("server_id"))); err != nil {
		return nil, err
	}
	if err := deployqueue.AdvanceAfterCancel(c.Unit, app, server); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Deployment cancelled successfully.", "deployment_uuid", deployment.Get("deployment_uuid"), "status", deployqueue.Cancelled))
}
