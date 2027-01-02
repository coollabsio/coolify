package applications

import (
	"database/sql"
	"errors"
	"time"

	"app/internal/additionalservers"
	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/deployresource"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/models"
)

const (
	standaloneDocker = `App\Models\StandaloneDocker`
	removeLimit      = 10 * time.Minute
)

// destination is a Docker network of the token team. It is nil when none matches.
func destination(c *apiwrite.Call, uuid string) (*models.StandaloneDocker, error) {
	found, err := models.ListOwned[models.StandaloneDocker](c.Ctx, c.P.TeamID, "id", "uuid=$2 AND server_id IN (SELECT id FROM servers WHERE deleted_at IS NULL)", uuid)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return found[0], nil
}

func isPrimary(app *apiwrite.Resource, network *models.StandaloneDocker) bool {
	return apiwrite.Int(app.Raw("destination_id")) == network.ID && app.Text("destination_type") == standaloneDocker
}

func canHostResources(u *apiwrite.Unit, server int64) (bool, error) {
	settings, err := models.SettingsOf(u.Ctx, server)
	if err != nil {
		return false, err
	}
	return settings.EffectiveRole() != "build", nil
}

func attached(c *apiwrite.Call, app *apiwrite.Resource, network int64) (bool, error) {
	return c.Exists("additional_destinations WHERE application_id=$1 AND standalone_docker_id=$2", app.ID(), network)
}

func AddDestination(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("destination_uuid", "required", "string")).Extra(in, "destination_uuid"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	app, err := findApplication(c, "update")
	if err != nil {
		return nil, err
	}
	network, err := destination(c, in.Text("destination_uuid"))
	if err != nil {
		return nil, err
	}
	if network == nil {
		return nil, apiwrite.NotFound("Destination")
	}
	id := network.ServerID
	if ok, err := canHostResources(c.Unit, id); err != nil {
		return nil, err
	} else if !ok {
		return nil, apiwrite.NotFound("Destination")
	}
	servers, err := c.List("server", "id", "id=$1", id)
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("placeResource", &apiwrite.Resource{Record: servers[0]}); err != nil {
		return nil, err
	}
	server, err := models.Of[models.Server](servers[0])
	if err != nil {
		return nil, err
	}
	model, err := models.Of[models.Application](app.Record)
	if err != nil {
		return nil, err
	}
	err = additionalservers.Attach(c.Unit, &c.P, model, network, server)
	if refused, ok := errors.AsType[additionalservers.Refusal](err); ok {
		return nil, apiwrite.FailMessage(422, string(refused))
	}
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.application.destination_added", apiwrite.M("team_id", c.P.TeamID, "application_uuid", app.UUID(), "destination_uuid", network.UUID)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("message", "Destination attached.", "uuid", network.UUID))
}

// RemoveDestination also cancels the deployments and stops the containers on the server.
func RemoveDestination(c *apiwrite.Call) (*apiwrite.Response, error) {
	app, err := findApplication(c, "update")
	if err != nil {
		return nil, err
	}
	if !c.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(403, "Missing required permissions: deploy. Removing the destination stops the containers of the application on that server, so it needs a token with the deploy permission.")
	}
	network, err := destination(c, c.Param("destination_uuid"))
	if err != nil {
		return nil, err
	}
	if network == nil {
		return nil, apiwrite.NotFound("Destination")
	}
	if isPrimary(app, network) {
		return nil, apiwrite.FailMessage(422, "Cannot remove the primary destination.")
	}
	var serverID int64
	var serverName string
	err = c.Tx.QueryRowContext(c.Ctx, `SELECT s.id,s.name FROM additional_destinations a JOIN servers s ON s.id=a.server_id
 WHERE a.application_id=$1 AND a.standalone_docker_id=$2 AND s.team_id=$3 AND s.deleted_at IS NULL`, app.ID(), network.ID, c.P.TeamID).Scan(&serverID, &serverName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apiwrite.NotFound("Destination")
	}
	if err != nil {
		return nil, err
	}
	model, err := models.Of[models.Application](app.Record)
	if err != nil {
		return nil, err
	}
	c.SlowReply(removeLimit)
	// A stop that started must also remove the server when the client disconnects.
	if err := c.Detach(); err != nil {
		return nil, err
	}
	env := &serverstate.Env{DB: c.DB, Remote: c.Remote, Write: c.Service, Now: c.Now, Cloud: c.Cloud}
	responds, err := additionalservers.Detach(c.Unit, env, "api", c.P.TeamID, model, network.ID, serverID)
	if failed, ok := errors.AsType[*remote.Error](err); ok {
		if failed.Code != 255 {
			return nil, apiwrite.FailMessage(422, failed.Message)
		}
		// SSH lost the server after the initial availability check.
		responds = false
		_, err = c.Tx.ExecContext(c.Ctx, "DELETE FROM additional_destinations WHERE application_id=$1 AND server_id=$2 AND standalone_docker_id=$3", app.ID(), serverID, network.ID)
		if err == nil {
			c.Dispatch(handoff.Job{Class: `App\Events\ApplicationStatusChanged`, Args: handoff.Args{"teamId": c.P.TeamID}})
		}
	}
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.application.destination_removed", apiwrite.M("team_id", c.P.TeamID, "application_uuid", app.UUID(), "destination_uuid", network.UUID)); err != nil {
		return nil, err
	}
	warnings := []string{}
	if !responds {
		warnings = append(warnings, "Server "+serverName+" does not respond, so the containers of this application may still run there.")
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Destination detached.", "warnings", warnings))
}

func DeployDestination(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	force := in.Boolean("force", false)
	app, err := findApplication(c, "deploy")
	if err != nil {
		return nil, err
	}
	network, err := destination(c, c.Param("destination_uuid"))
	if err != nil {
		return nil, err
	}
	if network == nil {
		return nil, apiwrite.NotFound("Destination")
	}
	if !isPrimary(app, network) {
		if found, err := attached(c, app, network.ID); err != nil {
			return nil, err
		} else if !found {
			return nil, apiwrite.FailMessage(422, "Destination is not attached to this application.")
		}
	}
	several, err := c.Exists("additional_destinations d JOIN servers s ON s.id=d.server_id WHERE d.application_id=$1 AND s.deleted_at IS NULL", app.ID())
	if err != nil {
		return nil, err
	}
	if several && app.Text("docker_registry_image_name") == "" {
		return nil, apiwrite.FailMessage(422, "A Docker registry image is required to deploy to multiple destinations.")
	}
	server, err := models.Find[models.Server](c.Ctx, network.ServerID)
	if err != nil {
		return nil, err
	}
	if ok, err := canHostResources(c.Unit, server.ID); err != nil {
		return nil, err
	} else if !ok {
		return nil, apiwrite.FailMessage(422, "The server of this destination cannot host resources.")
	}
	target, err := models.Record(c.Ctx, network)
	if err != nil {
		return nil, err
	}
	model, err := models.Of[models.Application](app.Record)
	if err != nil {
		return nil, err
	}
	result, uuid, err := deployresource.Queue(c, deployqueue.Request{
		Application: model, Force: force, SkipLimits: true, Server: server, Destination: target, OnlyThisServer: true, RejectBusy: true,
	})
	if err != nil {
		return nil, err
	}
	switch result.Status {
	case deployqueue.StatusBusy:
		return apiwrite.Message(409, "A deployment of this application is already queued or in progress on the server of this destination.")
	case deployqueue.StatusFull:
		return apiwrite.Message(400, result.Message)
	}
	if err := c.Audit("api.application.destination_deployed", auditContext(c, app, "destination_uuid", network.UUID, "deployment_uuid", uuid, "force_rebuild", force)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Deployment request queued.", "deployment_uuid", uuid))
}
