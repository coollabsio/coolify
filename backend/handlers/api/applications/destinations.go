package applications

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/deployqueue"
	"app/internal/deployresource"
	"app/models"
)

const standaloneDocker = `App\Models\StandaloneDocker`

// destination is a Docker network of the token team. It is nil when none matches.
func destination(c *apiwrite.Call, uuid string) (*models.StandaloneDocker, error) {
	found, err := models.List[models.StandaloneDocker](c.Ctx, "id", "uuid=$1 AND server_id IN (SELECT id FROM servers WHERE team_id=$2 AND deleted_at IS NULL)", uuid, c.P.TeamID)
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
	reason, err := cannotAttach(c, app, network, servers[0])
	if err != nil {
		return nil, err
	}
	if reason != "" {
		return nil, apiwrite.FailMessage(422, reason)
	}
	before, err := deployqueue.BuildPlanOf(c.Unit, app.Record)
	if err != nil {
		return nil, err
	}
	after := before
	after.Servers = append(slices.Clone(before.Servers), id)
	if err := deployqueue.AuthorizeBuildPlan(c.Unit, &c.P, app.Raw("environment_id"), before, after); err != nil {
		return nil, err
	}
	if _, err := c.Tx.ExecContext(c.Ctx, "INSERT INTO additional_destinations (application_id,standalone_docker_id,server_id) VALUES ($1,$2,$3)", app.ID(), network.ID, id); err != nil {
		return nil, err
	}
	if err := c.Audit("api.application.destination_added", apiwrite.M("team_id", c.P.TeamID, "application_uuid", app.UUID(), "destination_uuid", network.UUID)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("message", "Destination attached.", "uuid", network.UUID))
}

func cannotAttach(c *apiwrite.Call, app *apiwrite.Resource, network *models.StandaloneDocker, server *apiwrite.Record) (string, error) {
	if isPrimary(app, network) {
		return "Destination is already the primary destination.", nil
	}
	if found, err := attached(c, app, network.ID); err != nil || found {
		return "Destination is already attached.", err
	}
	primary, err := application.ServerOf(c.Unit, app.Record)
	if err != nil {
		return "", err
	}
	if primary != nil && primary.ID == server.ID() {
		return "Cannot attach a destination on the same server as the primary destination.", nil
	}
	if found, err := c.Exists("additional_destinations WHERE application_id=$1 AND server_id=$2", app.ID(), server.ID()); err != nil || found {
		return "A destination on this server is already attached.", err
	}
	// additionalServersUnavailableReason() and proxyMismatchReason().
	if app.Text("destination_type") == `App\Models\SwarmDocker` {
		return "Applications on Docker Swarm cannot use multiple servers.", nil
	}
	if app.Text("build_pack") == "dockercompose" {
		return "Docker Compose applications cannot use multiple servers.", nil
	}
	if found, err := models.Exists[models.LocalPersistentVolume](c.Ctx, "resource_id=$1 AND resource_type=$2", app.ID(), `App\Models\Application`); err != nil || found {
		return "Applications with persistent storage cannot use multiple servers because volumes are not shared between servers.", err
	}
	if apiwrite.Int(app.Raw("replicas")) > 1 {
		return "Replicas run on one server. Set the replicas to 1 to use multiple servers.", nil
	}
	routing := []string{"TRAEFIK", "CADDY"}
	own := apiwrite.String(apiwrite.ServerProxy(server).Get("type"))
	if primary == nil || !slices.Contains(routing, primary.ProxyType()) || !slices.Contains(routing, own) || primary.ProxyType() == own {
		return "", nil
	}
	return "The primary server uses " + primary.ProxyType() + " and " + server.Text("name") + " uses " + own + ". All servers of an application must use the same proxy, because they share the same proxy labels.", nil
}

func RemoveDestination(c *apiwrite.Call) (*apiwrite.Response, error) {
	app, err := findApplication(c, "update")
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
	if isPrimary(app, network) {
		return nil, apiwrite.FailMessage(422, "Cannot remove the primary destination.")
	}
	result, err := c.Tx.ExecContext(c.Ctx, "DELETE FROM additional_destinations WHERE application_id=$1 AND standalone_docker_id=$2", app.ID(), network.ID)
	if err != nil {
		return nil, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, apiwrite.NotFound("Destination")
	}
	if err := c.Audit("api.application.destination_removed", apiwrite.M("team_id", c.P.TeamID, "application_uuid", app.UUID(), "destination_uuid", network.UUID)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Destination detached.")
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
	servers, err := c.List("server", "id", "id=$1", network.ServerID)
	if err != nil {
		return nil, err
	}
	if ok, err := canHostResources(c.Unit, servers[0].ID()); err != nil {
		return nil, err
	} else if !ok {
		return nil, apiwrite.FailMessage(422, "The server of this destination cannot host resources.")
	}
	target, err := models.Record(c.Ctx, network)
	if err != nil {
		return nil, err
	}
	result, uuid, err := deployresource.Queue(c, deployqueue.Request{
		Application: app.Record, Force: force, SkipLimits: true, Server: servers[0], Destination: target, OnlyThisServer: true, RejectBusy: true,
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
