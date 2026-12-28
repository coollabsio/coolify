package deployments

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/additionalservers"
	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/serverstate"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/models"
)

// Servers is the section with the server of a database.
var Servers = resources.Section{Component: "Servers", Props: serversProps}

// ServerAction answers a failed operation with an error toast, whose text PHP does not escape. A missing record and a
// denied policy keep their status.
func ServerAction(ability string, run func(p *resources.Page) (*webauth.Response, error)) webauth.Handler {
	return resources.Action(ability, func(p *resources.Page) (*webauth.Response, error) {
		response, err := run(p)
		if err == nil {
			return response, nil
		}
		switch err.(type) {
		case *webauth.Abort, *webauth.Invalid:
			return nil, err
		}
		if reply, ok := apiwrite.Failure(err); ok && (reply.Status == http.StatusForbidden || reply.Status == http.StatusNotFound) {
			return nil, err
		}
		if text, ok := resourcepage.Shown(err); ok {
			return resources.Error(p.Context, text)
		}
		return nil, err
	})
}

// restartLimit is the restart count when Coolify stopped the container, or nil.
func restartLimit(p *resources.Page, status string) any {
	stopped := strings.HasPrefix(status, "exited") && p.Record.Raw("restart_limit_reached") == true
	if p.Type == "application" {
		stopped = stopped && p.Record.Raw("container_present") == true
	}
	if !stopped {
		return nil
	}
	return inertia.P("count", max(apiwrite.Int(p.Record.Raw("restart_count")), apiwrite.Int(p.Record.Raw("max_restart_count"))))
}

// additional is one row of $application->additional_networks.
type additional struct {
	network, server int64
	status          string
}

func additionalNetworks(p *resources.Page) (list []additional, err error) {
	rows, err := p.Unit.Tx.QueryContext(p.Unit.Ctx, "SELECT standalone_docker_id,server_id,status FROM additional_destinations WHERE application_id=$1 ORDER BY id", p.Record.ID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a additional
		if err := rows.Scan(&a.network, &a.server, &a.status); err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

func serverProps(p *resources.Page, server *models.Server) inertia.Props {
	return inertia.P("serverName", server.Name, "serverAddress", server.IP, "serverUrl", p.Path("server.show", "server_uuid", server.UUID))
}

func serversProps(p *resources.Page) (inertia.Props, error) {
	network, server, err := resourcepage.PrimaryNetwork(p)
	if err != nil {
		return nil, err
	}
	status, err := p.Status()
	if err != nil {
		return nil, err
	}
	primary := append(serverProps(p, server), inertia.P("network", network.Text("network"), "restartLimit", restartLimit(p, status))...)
	if p.Type != "application" {
		return inertia.P("isApplication", false, "primary", append(primary, inertia.P("status", p.Record.Text("status"))...)), nil
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	unavailable, err := additionalservers.Unavailable(p.Unit, app)
	if err != nil {
		return nil, err
	}
	added, err := additionalNetworks(p)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, a := range added {
		ids = append(ids, a.network)
	}
	addedNetworks, err := models.Related[models.StandaloneDocker](p.Unit.Ctx, ids)
	if err != nil {
		return nil, err
	}
	more, networks := []inertia.Props{}, []inertia.Props{}
	for _, a := range added {
		network := addedNetworks[a.network]
		if network == nil {
			continue
		}
		on, err := models.First[models.Server](p.Unit.Ctx, "id", "id=$1", network.ServerID)
		if err != nil {
			return nil, err
		}
		if on == nil {
			return nil, resourcepage.ErrServerGone
		}
		more = append(more, append(append(inertia.P("id", a.network, "serverId", on.ID), serverProps(p, on)...), inertia.P("network", network.Network, "status", a.status)...))
	}
	var reason any = unavailable
	if unavailable == "" {
		reason = nil
		if networks, err = availableNetworks(p, network, server, added); err != nil {
			return nil, err
		}
	}
	return inertia.P("isApplication", true, "canUpdate", update, "canDeploy", p.Place.Allows("deploy"), "isCompose", app.BuildPack == "dockercompose",
		"additionalServersUnavailableReason", reason,
		"primary", append(primary, inertia.P("status", status, "networkId", network.ID(), "serverId", server.ID)...),
		"additional", more, "networks", networks,
		"urls", inertia.P("stop", p.Link("scaling.stop"), "redeploy", p.Link("scaling.redeploy"), "promote", p.Link("scaling.promote"), "add", p.Link("scaling.add"), "remove", p.Link("scaling.remove"))), nil
}

// availableNetworks are the networks of other usable servers that the user may place the application on.
func availableNetworks(p *resources.Page, primary *apiwrite.Record, primaryServer *models.Server, added []additional) ([]inertia.Props, error) {
	networks, servers := map[int64]bool{primary.ID(): true}, map[int64]bool{primaryServer.ID: true}
	for _, a := range added {
		networks[a.network], servers[a.server] = true, true
	}
	list, err := models.ListOwned[models.Server](p.Unit.Ctx, p.TeamID, "name", `id IN (SELECT server_id FROM server_settings WHERE is_reachable AND is_usable AND NOT is_swarm_worker AND NOT force_disabled)`)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, server := range list {
		ids = append(ids, server.ID)
	}
	found, err := models.RelatedMany[models.StandaloneDocker](p.Unit.Ctx, "id", "server_id", ids)
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, server := range list {
		if servers[server.ID] {
			continue
		}
		if ok, err := usableBy(p, server); err != nil {
			return nil, err
		} else if !ok {
			continue
		}
		for _, network := range found[server.ID] {
			if !networks[network.ID] {
				out = append(out, inertia.P("id", network.ID, "serverId", server.ID, "serverName", server.Name, "serverAddress", server.IP, "name", network.Name))
			}
		}
	}
	return out, nil
}

// usableBy tells whether the server hosts resources and the user may place resources on it.
func usableBy(p *resources.Page, server *models.Server) (bool, error) {
	settings, err := models.SettingsOf(p.Unit.Ctx, server.ID)
	if err != nil || settings == nil || settings.EffectiveRole() == "build" {
		return false, err
	}
	err = placeOn(p, server)
	if _, denied := apiwrite.Failure(err); denied {
		return false, nil
	}
	return err == nil, err
}

func placeOn(p *resources.Page, server *models.Server) error {
	record, err := models.Record(p.Unit.Ctx, server)
	if err != nil {
		return err
	}
	return resourcepage.CallOf(p).Authorize("placeResource", &apiwrite.Resource{Record: record})
}

// teamServer is a server of the team of the application.
func teamServer(p *resources.Page, id int64) (*models.Server, error) {
	server, err := models.FirstOwned[models.Server](p.Unit.Ctx, p.TeamID, "id", "id=$2", id)
	if err == nil && server == nil {
		err = resourcepage.MissingID("Server", id)
	}
	return server, err
}

// usableServer is findUsableServer(): the server, or the error toast when it cannot take a deployment now.
func usableServer(p *resources.Page, id int64, title string) (*models.Server, *resources.Toast, error) {
	server, err := teamServer(p, id)
	if err != nil {
		return nil, nil, err
	}
	settings, err := models.SettingsOf(p.Unit.Ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if settings == nil {
		return nil, nil, errors.New("the server has no settings")
	}
	if !settings.IsReachable || !settings.IsUsable {
		return nil, &resources.Toast{Type: "error", Title: title, Text: "The server " + server.Name + " is not reachable. Check the connection on the server page and try again."}, nil
	}
	if settings.ForceDisabled || settings.IsSwarmWorker || settings.EffectiveRole() == "build" {
		return nil, &resources.Toast{Type: "error", Title: title, Text: "The server " + server.Name + " cannot host resources."}, nil
	}
	return server, nil, nil
}

// networkAndServer are the validated networkId and serverId.
func networkAndServer(p *resources.Page) (network, server int64, err error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("networkId", "required|integer"), apiwrite.F("serverId", "required|integer"))
	return apiwrite.Int(in.Get("networkId")), apiwrite.Int(in.Get("serverId")), err
}

func attachedNetwork(p *resources.Page, network, server int64) (bool, error) {
	return p.Unit.Exists("additional_destinations WHERE application_id=$1 AND server_id=$2 AND standalone_docker_id=$3", p.Record.ID(), server, network)
}

func functional(p *resources.Page, env *serverstate.Env, server *models.Server) (bool, error) {
	loaded, err := serverstate.Load(p, p.Unit.Tx, server.ID)
	return err == nil && loaded != nil && env.Functional(loaded), err
}

func StopOnServer(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("serverId", "required|integer"))
	if err != nil {
		return nil, err
	}
	server, err := teamServer(p, apiwrite.Int(in.Get("serverId")))
	if err != nil {
		return nil, err
	}
	network, primary, err := resourcepage.PrimaryNetwork(p)
	if err != nil {
		return nil, err
	}
	if apiwrite.Int(network.Raw("server_id")) != server.ID {
		if found, err := p.Unit.Exists("additional_destinations WHERE application_id=$1 AND server_id=$2", p.Record.ID(), server.ID); err != nil {
			return nil, err
		} else if !found {
			return nil, &webauth.Abort{Status: http.StatusNotFound}
		}
	}
	env, err := resourcepage.Environment(p.Context)
	if err != nil {
		return nil, err
	}
	settings, err := models.SettingsOf(p.Unit.Ctx, primary.ID)
	if err != nil {
		return nil, err
	}
	swarm := settings != nil && (settings.IsSwarmManager || settings.IsSwarmWorker)
	if ready, err := functional(p, env, server); err != nil {
		return nil, err
	} else if !ready && !swarm {
		return resources.Error(p.Context, "Server "+server.Name+" is not functional.")
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	if err := additionalservers.Stop(p.Unit, env, app, server.ID); err != nil {
		return nil, err
	}
	if err := p.Unit.Audit("ui.application.destination_stopped", apiwrite.M("team_id", p.TeamID, "application_uuid", app.UUID, "application_name", app.Name,
		"server_uuid", server.UUID, "server_name", server.Name)); err != nil {
		return nil, err
	}
	if err := resourcepage.RefreshPrimary(p, env); err != nil {
		return nil, err
	}
	return resourcepage.Answer(p.Context, nil)
}

func RedeployOnServer(p *resources.Page) (*webauth.Response, error) {
	networkID, serverID, err := networkAndServer(p)
	if err != nil {
		return nil, err
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	several, err := p.Unit.Exists("additional_destinations d JOIN servers s ON s.id=d.server_id WHERE d.application_id=$1 AND s.deleted_at IS NULL", app.ID)
	if err != nil {
		return nil, err
	}
	const title = "Failed to deploy."
	if several && phpvalue.OrEmpty(app.DockerRegistryImageName) == "" {
		return resourcepage.Answer(p.Context, nil, resources.Toast{Type: "error", Title: title, Text: `Before deploying to multiple servers, you must first set a Docker image in the General tab.<br>More information here: <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/multiple-servers">documentation</a>`})
	}
	server, refused, err := usableServer(p, serverID, title)
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return resourcepage.Answer(p.Context, nil, *refused)
	}
	network, err := webplace.First(p.Unit, "standalone_docker", "id", "id=$1 AND server_id=$2", networkID, server.ID)
	if err != nil {
		return nil, err
	}
	if network == nil {
		return resources.Error(p.Context, "") // An ItemNotFoundException has no text.
	}
	if apiwrite.Int(phpvalue.Nullable(app.DestinationID)) != network.ID() || phpvalue.OrEmpty(app.DestinationType) != network.Model.Class {
		if found, err := attachedNetwork(p, network.ID(), server.ID); err != nil {
			return nil, err
		} else if !found {
			return nil, &webauth.Abort{Status: http.StatusNotFound}
		}
	}
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	result, err := deployqueue.Queue(p.Unit, deployqueue.Request{Application: app, UUID: uuid, Server: server, Destination: network, OnlyThisServer: true, SkipLimits: true})
	if err != nil {
		return toastOf(p.Context, err)
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return resourcepage.Answer(p.Context, nil, resources.Toast{Type: "error", Title: "Deployment queue full", Text: result.Message})
	case deployqueue.StatusSkipped:
		return resourcepage.Answer(p.Context, nil, resources.Toast{Type: "success", Title: "Deployment skipped", Text: result.Message})
	}
	return resourcepage.Answer(p.Context, inertia.P("redirect", resourcepage.DeploymentURL(p.Context, resourcepage.Of(p), uuid)))
}

func PromoteServer(p *resources.Page) (*webauth.Response, error) {
	networkID, serverID, err := networkAndServer(p)
	if err != nil {
		return nil, err
	}
	server, refused, err := usableServer(p, serverID, "Failed to promote.")
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return resourcepage.Answer(p.Context, nil, *refused)
	}
	class := apiwrite.ModelOf("standalone_docker").Class
	if p.Record.Text("destination_type") != class {
		return resourcepage.Answer(p.Context, nil, resources.Toast{Type: "error", Title: "Failed to promote.", Text: "The primary server uses Docker Swarm, so it cannot become an additional server."})
	}
	network, err := models.First[models.StandaloneDocker](p.Unit.Ctx, "id", "id=$1 AND server_id=$2", networkID, server.ID)
	if err != nil {
		return nil, err
	}
	if network == nil {
		return nil, resourcepage.MissingID("StandaloneDocker", networkID)
	}
	if found, err := attachedNetwork(p, network.ID, server.ID); err != nil {
		return nil, err
	} else if !found {
		return nil, &webauth.Abort{Status: http.StatusNotFound}
	}
	main, mainServer, err := resourcepage.PrimaryNetwork(p)
	if err != nil {
		return nil, err
	}
	if err := authorizeServers(p, func(servers []int64) []int64 {
		return append([]int64{server.ID}, slices.DeleteFunc(servers, func(id int64) bool { return id == server.ID })...)
	}); err != nil {
		return nil, err
	}
	if err := p.Record.Set("destination_id", network.ID); err != nil {
		return nil, err
	}
	if err := p.Unit.Save(p.Record); err != nil {
		return nil, err
	}
	if _, err := p.Unit.Tx.ExecContext(p.Unit.Ctx, "DELETE FROM additional_destinations WHERE application_id=$1 AND server_id=$2 AND standalone_docker_id=$3", p.Record.ID(), server.ID, network.ID); err != nil {
		return nil, err
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	if err := additionalservers.Insert(p.Unit, app, main.ID(), mainServer.ID); err != nil {
		return nil, err
	}
	env, err := resourcepage.Environment(p.Context)
	if err != nil {
		return nil, err
	}
	if err := resourcepage.RefreshPrimary(p, env); err != nil {
		return nil, err
	}
	return resourcepage.Answer(p.Context, nil)
}

// authorizeServers checks a change of the servers of the application, the main one first.
func authorizeServers(p *resources.Page, change func([]int64) []int64) error {
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return err
	}
	before, err := deployqueue.BuildPlanOf(p.Unit, app)
	if err != nil {
		return err
	}
	after := before
	after.Servers = change(slices.Clone(before.Servers))
	return deployqueue.AuthorizeBuildPlan(p.Unit, p.Unit.Principal(), app.EnvironmentID, before, after)
}

func AddServer(p *resources.Page) (*webauth.Response, error) {
	networkID, serverID, err := networkAndServer(p)
	if err != nil {
		return nil, err
	}
	const title = "Failed to add server."
	server, refused, err := usableServer(p, serverID, title)
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return resourcepage.Answer(p.Context, nil, *refused)
	}
	if err := placeOn(p, server); err != nil {
		return nil, err
	}
	network, err := models.First[models.StandaloneDocker](p.Unit.Ctx, "id", "id=$1 AND server_id=$2", networkID, server.ID)
	if err != nil {
		return nil, err
	}
	if network == nil {
		return nil, resourcepage.MissingID("StandaloneDocker", networkID)
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	err = additionalservers.Attach(p.Unit, p.Unit.Principal(), app, network, server)
	if refused, ok := errors.AsType[additionalservers.Refusal](err); ok && refused != additionalservers.ErrAttached {
		return resourcepage.Answer(p.Context, nil, resources.Toast{Type: "error", Title: title, Text: string(refused)})
	} else if !ok && err != nil {
		return nil, err
	}
	return resourcepage.Answer(p.Context, nil)
}

// RemoveServer stops the application on an additional server and removes the server. A server that does not respond is
// removed too, with a warning.
func RemoveServer(p *resources.Page) (*webauth.Response, error) {
	networkID, serverID, err := networkAndServer(p)
	if err != nil {
		return nil, err
	}
	if err := p.EnsurePassword(p.Form().Text("password")); err != nil {
		return nil, err
	}
	one := func(kind, title, text string) (*webauth.Response, error) {
		return p.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", kind, "title", title, "description", text)))
	}
	main, mainServer, err := resourcepage.PrimaryNetwork(p)
	if err != nil {
		return nil, err
	}
	if mainServer.ID == serverID && main.ID() == networkID {
		return one("error", "You are trying to remove the main server.", "")
	}
	server, err := teamServer(p, serverID)
	if err != nil {
		return nil, err
	}
	if found, err := attachedNetwork(p, networkID, server.ID); err != nil {
		return nil, err
	} else if !found {
		return nil, &webauth.Abort{Status: http.StatusNotFound}
	}
	env, err := resourcepage.Environment(p.Context)
	if err != nil {
		return nil, err
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	responds, err := additionalservers.Detach(p.Unit, env, "ui", p.TeamID, app, networkID, serverID)
	if err != nil {
		text, ok := resourcepage.Shown(err)
		if !ok {
			return nil, err
		}
		return one("error", "Error", resources.E(text))
	}
	if !responds {
		return one("warning", "Server "+server.Name+" does not respond, so the containers of this application may still run there.", "")
	}
	return p.JSON(http.StatusOK, []any{})
}
