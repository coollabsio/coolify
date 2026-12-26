package webdeployments

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/containerstatus"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"
)

func init() {
	webresource.AddSection(webresource.Section{Routes: []string{"project.database.servers"}, Component: "Servers", Props: serversProps})
	webresource.AddAction(onlyApplication, "scaling.stop", serverAction("deploy", stopOnServer))
	webresource.AddAction(onlyApplication, "scaling.redeploy", serverAction("deploy", redeployOnServer))
	webresource.AddAction(onlyApplication, "scaling.promote", serverAction("update", promoteServer))
	webresource.AddAction(onlyApplication, "scaling.add", serverAction("update", addServer))
	webresource.AddAction(onlyApplication, "scaling.remove", webresource.Action("update", removeServer))
}

// serverAction answers a failed operation with an error toast, whose text PHP does not escape. A missing record and a
// denied policy keep their status.
func serverAction(ability string, run func(p *webresource.Page) (*webauth.Response, error)) webauth.Handler {
	return webresource.Action(ability, func(p *webresource.Page) (*webauth.Response, error) {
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
		if text, ok := shown(err); ok {
			return webresource.Error(p.Context, text)
		}
		return nil, err
	})
}

// errServerGone gives a 500, as the missing record does in PHP.
var errServerGone = errors.New("the server of the resource is gone")

func primaryNetwork(p *webresource.Page) (network, server *apiwrite.Record, err error) {
	kind := "standalone_docker"
	if p.Record.Text("destination_type") == apiwrite.ModelOf("swarm_docker").Class {
		kind = "swarm_docker"
	}
	if network, err = webplace.First(p.Unit, kind, "id", "id=$1", p.Record.Raw("destination_id")); err != nil {
		return nil, nil, err
	}
	if network != nil {
		server, err = webplace.First(p.Unit, "server", "id", "id=$1", network.Raw("server_id"))
	}
	if err == nil && server == nil {
		err = errServerGone
	}
	return network, server, err
}

// restartLimit is the restart count when Coolify stopped the container, or nil.
func restartLimit(p *webresource.Page, status string) any {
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

func additionalNetworks(p *webresource.Page) (list []additional, err error) {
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

func serverProps(p *webresource.Page, server *apiwrite.Record) inertia.Props {
	return inertia.P("serverName", server.Text("name"), "serverAddress", server.Text("ip"), "serverUrl", p.Path("server.show", "server_uuid", server.UUID()))
}

func serversProps(p *webresource.Page) (inertia.Props, error) {
	network, server, err := primaryNetwork(p)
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
	unavailable, err := additionalUnavailable(p)
	if err != nil {
		return nil, err
	}
	added, err := additionalNetworks(p)
	if err != nil {
		return nil, err
	}
	more, networks := []inertia.Props{}, []inertia.Props{}
	for _, a := range added {
		network, err := webplace.First(p.Unit, "standalone_docker", "id", "id=$1", a.network)
		if err != nil {
			return nil, err
		}
		if network == nil {
			continue
		}
		on, err := webplace.First(p.Unit, "server", "id", "id=$1", network.Raw("server_id"))
		if err != nil {
			return nil, err
		}
		if on == nil {
			return nil, errServerGone
		}
		more = append(more, append(append(inertia.P("id", a.network, "serverId", on.ID()), serverProps(p, on)...), inertia.P("network", network.Text("network"), "status", a.status)...))
	}
	var reason any = unavailable
	if unavailable == "" {
		reason = nil
		if networks, err = availableNetworks(p, network, server, added); err != nil {
			return nil, err
		}
	}
	return inertia.P("isApplication", true, "canUpdate", update, "canDeploy", p.Place.Allows("deploy"), "isCompose", p.Record.Text("build_pack") == "dockercompose",
		"additionalServersUnavailableReason", reason,
		"primary", append(primary, inertia.P("status", status, "networkId", network.ID(), "serverId", server.ID())...),
		"additional", more, "networks", networks,
		"urls", inertia.P("stop", p.Link("scaling.stop"), "redeploy", p.Link("scaling.redeploy"), "promote", p.Link("scaling.promote"), "add", p.Link("scaling.add"), "remove", p.Link("scaling.remove"))), nil
}

// availableNetworks are the networks of other usable servers that the user may place the application on.
func availableNetworks(p *webresource.Page, primary, primaryServer *apiwrite.Record, added []additional) ([]inertia.Props, error) {
	networks, servers := map[int64]bool{primary.ID(): true}, map[int64]bool{primaryServer.ID(): true}
	for _, a := range added {
		networks[a.network], servers[a.server] = true, true
	}
	list, err := p.Unit.List("server", "name", `team_id=$1 AND id IN (SELECT server_id FROM server_settings WHERE is_reachable AND is_usable AND NOT is_swarm_worker AND NOT force_disabled)`, p.TeamID)
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, server := range list {
		if servers[server.ID()] {
			continue
		}
		if ok, err := usableBy(p, server); err != nil {
			return nil, err
		} else if !ok {
			continue
		}
		found, err := p.Unit.List("standalone_docker", "id", "server_id=$1", server.ID())
		if err != nil {
			return nil, err
		}
		for _, network := range found {
			if !networks[network.ID()] {
				out = append(out, inertia.P("id", network.ID(), "serverId", server.ID(), "serverName", server.Text("name"), "serverAddress", server.Text("ip"), "name", network.Text("name")))
			}
		}
	}
	return out, nil
}

// usableBy tells whether the server hosts resources and the user may place resources on it.
func usableBy(p *webresource.Page, server *apiwrite.Record) (bool, error) {
	settings, err := p.Unit.ServerSettings(server.ID())
	if err != nil || settings == nil || apiwrite.ServerRole(settings) == "build" {
		return false, err
	}
	err = placeOn(p, server)
	if _, denied := apiwrite.Failure(err); denied {
		return false, nil
	}
	return err == nil, err
}

func placeOn(p *webresource.Page, server *apiwrite.Record) error {
	call := &apiwrite.Call{Unit: p.Unit, R: p.R, P: *p.Unit.Principal()}
	return call.Authorize("placeResource", &apiwrite.Resource{Record: server})
}

// additionalUnavailable is Application::additionalServersUnavailableReason() without a server, "" without a reason.
func additionalUnavailable(p *webresource.Page) (string, error) {
	switch {
	case p.Record.Text("destination_type") == apiwrite.ModelOf("swarm_docker").Class:
		return "Applications on Docker Swarm cannot use multiple servers.", nil
	case p.Record.Text("build_pack") == "dockercompose":
		return "Docker Compose applications cannot use multiple servers.", nil
	}
	found, err := p.Unit.Exists("local_persistent_volumes WHERE resource_id=$1 AND resource_type=$2", p.Record.ID(), p.Record.Model.Class)
	if err != nil {
		return "", err
	}
	if found {
		return "Applications with persistent storage cannot use multiple servers because volumes are not shared between servers.", nil
	}
	if apiwrite.Int(p.Record.Raw("replicas")) > 1 {
		return "Replicas run on one server. Set the replicas to 1 to use multiple servers.", nil
	}
	return "", nil
}

// proxyMismatch is Application::proxyMismatchReason(), "" without a reason.
func proxyMismatch(primary, other *apiwrite.Record) string {
	routes := func(proxy string) bool { return proxy == "TRAEFIK" || proxy == "CADDY" }
	own, theirs := apiwrite.String(apiwrite.ServerProxy(primary).Get("type")), apiwrite.String(apiwrite.ServerProxy(other).Get("type"))
	if own == theirs || !routes(own) || !routes(theirs) {
		return ""
	}
	return "The primary server uses " + own + " and " + other.Text("name") + " uses " + theirs + ". All servers of an application must use the same proxy, because they share the same proxy labels."
}

func missingID(model string, id int64) error {
	return &webauth.Abort{Status: http.StatusNotFound, Message: fmt.Sprintf(`No query results for model [App\Models\%s] %d`, model, id)}
}

// teamServer is a server of the team of the application.
func teamServer(p *webresource.Page, id int64) (*apiwrite.Record, error) {
	server, err := webplace.First(p.Unit, "server", "id", "id=$1 AND team_id=$2", id, p.TeamID)
	if err == nil && server == nil {
		return nil, missingID("Server", id)
	}
	return server, err
}

// usableServer is findUsableServer(): the server, or the error toast when it cannot take a deployment now.
func usableServer(p *webresource.Page, id int64, title string) (*apiwrite.Record, *toast, error) {
	server, err := teamServer(p, id)
	if err != nil {
		return nil, nil, err
	}
	settings, err := p.Unit.ServerSettings(id)
	if err != nil {
		return nil, nil, err
	}
	if settings == nil {
		return nil, nil, errors.New("the server has no settings")
	}
	on := func(field string) bool { return apiwrite.Bool(settings.Raw(field)) }
	if !on("is_reachable") || !on("is_usable") {
		return nil, &toast{Type: "error", Title: title, Text: "The server " + server.Text("name") + " is not reachable. Check the connection on the server page and try again."}, nil
	}
	if on("force_disabled") || on("is_swarm_worker") || apiwrite.ServerRole(settings) == "build" {
		return nil, &toast{Type: "error", Title: title, Text: "The server " + server.Text("name") + " cannot host resources."}, nil
	}
	return server, nil, nil
}

// networkAndServer are the validated networkId and serverId.
func networkAndServer(p *webresource.Page) (network, server int64, err error) {
	in, err := validate(p.Context, apiwrite.F("networkId", "required|integer"), apiwrite.F("serverId", "required|integer"))
	return apiwrite.Int(in.Get("networkId")), apiwrite.Int(in.Get("serverId")), err
}

func attachedNetwork(p *webresource.Page, network, server int64) (bool, error) {
	return p.Unit.Exists("additional_destinations WHERE application_id=$1 AND server_id=$2 AND standalone_docker_id=$3", p.Record.ID(), server, network)
}

// refreshPrimary is refreshServers(): it reads the containers of the primary server.
func refreshPrimary(p *webresource.Page, env *serverstate.Env) error {
	_, primary, err := primaryNetwork(p)
	if err != nil {
		return err
	}
	if err := p.Unit.Commit(); err != nil {
		return err
	}
	server, err := serverstate.Load(p, env.DB, primary.ID())
	if err != nil || server == nil || !env.Functional(server) {
		return err
	}
	return containerstatus.Update(p, env, server, nil)
}

// stopContainers is StopApplicationOneServer.
func stopContainers(p *webresource.Page, env *serverstate.Env, server *apiwrite.Record) error {
	if err := p.Unit.Commit(); err != nil {
		return err
	}
	return stopping.Deps{Env: env}.ApplicationOnServer(p, p.Record.ID(), server.ID())
}

func functional(p *webresource.Page, env *serverstate.Env, server *apiwrite.Record) (bool, error) {
	loaded, err := serverstate.Load(p, p.Unit.Tx, server.ID())
	return err == nil && loaded != nil && env.Functional(loaded), err
}

func stopOnServer(p *webresource.Page) (*webauth.Response, error) {
	in, err := validate(p.Context, apiwrite.F("serverId", "required|integer"))
	if err != nil {
		return nil, err
	}
	server, err := teamServer(p, apiwrite.Int(in.Get("serverId")))
	if err != nil {
		return nil, err
	}
	network, primary, err := primaryNetwork(p)
	if err != nil {
		return nil, err
	}
	if apiwrite.Int(network.Raw("server_id")) != server.ID() {
		if found, err := p.Unit.Exists("additional_destinations WHERE application_id=$1 AND server_id=$2", p.Record.ID(), server.ID()); err != nil {
			return nil, err
		} else if !found {
			return nil, &webauth.Abort{Status: http.StatusNotFound}
		}
	}
	env, err := environment(p.Context)
	if err != nil {
		return nil, err
	}
	settings, err := p.Unit.ServerSettings(primary.ID())
	if err != nil {
		return nil, err
	}
	swarm := settings != nil && (apiwrite.Bool(settings.Raw("is_swarm_manager")) || apiwrite.Bool(settings.Raw("is_swarm_worker")))
	if ready, err := functional(p, env, server); err != nil {
		return nil, err
	} else if !ready && !swarm {
		return webresource.Error(p.Context, "Server "+server.Text("name")+" is not functional.")
	}
	if err := stopContainers(p, env, server); err != nil {
		return nil, err
	}
	if err := p.Unit.Audit("ui.application.destination_stopped", apiwrite.M("team_id", p.TeamID, "application_uuid", p.Record.UUID(), "application_name", p.Record.Get("name"),
		"server_uuid", server.UUID(), "server_name", server.Get("name"))); err != nil {
		return nil, err
	}
	if err := refreshPrimary(p, env); err != nil {
		return nil, err
	}
	return answer(p.Context, nil)
}

func redeployOnServer(p *webresource.Page) (*webauth.Response, error) {
	networkID, serverID, err := networkAndServer(p)
	if err != nil {
		return nil, err
	}
	several, err := p.Unit.Exists("additional_destinations d JOIN servers s ON s.id=d.server_id WHERE d.application_id=$1 AND s.deleted_at IS NULL", p.Record.ID())
	if err != nil {
		return nil, err
	}
	const title = "Failed to deploy."
	if several && p.Record.Text("docker_registry_image_name") == "" {
		return answer(p.Context, nil, toast{Type: "error", Title: title, Text: `Before deploying to multiple servers, you must first set a Docker image in the General tab.<br>More information here: <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/multiple-servers">documentation</a>`})
	}
	server, refused, err := usableServer(p, serverID, title)
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return answer(p.Context, nil, *refused)
	}
	network, err := webplace.First(p.Unit, "standalone_docker", "id", "id=$1 AND server_id=$2", networkID, server.ID())
	if err != nil {
		return nil, err
	}
	if network == nil {
		return webresource.Error(p.Context, "") // An ItemNotFoundException has no text.
	}
	if apiwrite.Int(p.Record.Raw("destination_id")) != network.ID() || p.Record.Text("destination_type") != network.Model.Class {
		if found, err := attachedNetwork(p, network.ID(), server.ID()); err != nil {
			return nil, err
		} else if !found {
			return nil, &webauth.Abort{Status: http.StatusNotFound}
		}
	}
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	result, err := deployqueue.Queue(p.Unit, deployqueue.Request{Application: p.Record, UUID: uuid, Server: server, Destination: network, OnlyThisServer: true, SkipLimits: true})
	if err != nil {
		return nil, err
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return answer(p.Context, nil, toast{Type: "error", Title: "Deployment queue full", Text: result.Message})
	case deployqueue.StatusSkipped:
		return answer(p.Context, nil, toast{Type: "success", Title: "Deployment skipped", Text: result.Message})
	}
	return answer(p.Context, inertia.P("redirect", deploymentURL(p.Context, of(p), uuid)))
}

func promoteServer(p *webresource.Page) (*webauth.Response, error) {
	networkID, serverID, err := networkAndServer(p)
	if err != nil {
		return nil, err
	}
	server, refused, err := usableServer(p, serverID, "Failed to promote.")
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return answer(p.Context, nil, *refused)
	}
	class := apiwrite.ModelOf("standalone_docker").Class
	if p.Record.Text("destination_type") != class {
		return answer(p.Context, nil, toast{Type: "error", Title: "Failed to promote.", Text: "The primary server uses Docker Swarm, so it cannot become an additional server."})
	}
	network, err := webplace.First(p.Unit, "standalone_docker", "id", "id=$1 AND server_id=$2", networkID, server.ID())
	if err != nil {
		return nil, err
	}
	if network == nil {
		return nil, missingID("StandaloneDocker", networkID)
	}
	if found, err := attachedNetwork(p, network.ID(), server.ID()); err != nil {
		return nil, err
	} else if !found {
		return nil, &webauth.Abort{Status: http.StatusNotFound}
	}
	main, mainServer, err := primaryNetwork(p)
	if err != nil {
		return nil, err
	}
	if err := authorizeServers(p, func(servers []int64) []int64 {
		return append([]int64{server.ID()}, slices.DeleteFunc(servers, func(id int64) bool { return id == server.ID() })...)
	}); err != nil {
		return nil, err
	}
	if err := p.Record.Set("destination_id", network.ID()); err != nil {
		return nil, err
	}
	if err := p.Unit.Save(p.Record); err != nil {
		return nil, err
	}
	if _, err := p.Unit.Tx.ExecContext(p.Unit.Ctx, "DELETE FROM additional_destinations WHERE application_id=$1 AND server_id=$2 AND standalone_docker_id=$3", p.Record.ID(), server.ID(), network.ID()); err != nil {
		return nil, err
	}
	if err := attachNetwork(p, main.ID(), mainServer.ID()); err != nil {
		return nil, err
	}
	env, err := environment(p.Context)
	if err != nil {
		return nil, err
	}
	if err := refreshPrimary(p, env); err != nil {
		return nil, err
	}
	return answer(p.Context, nil)
}

// authorizeServers checks a change of the servers of the application, the main one first.
func authorizeServers(p *webresource.Page, change func([]int64) []int64) error {
	before, err := deployqueue.BuildPlanOf(p.Unit, p.Record)
	if err != nil {
		return err
	}
	after := before
	after.Servers = change(slices.Clone(before.Servers))
	return deployqueue.AuthorizeBuildPlan(p.Unit, p.Unit.Principal(), p.Record.Raw("environment_id"), before, after)
}

func attachNetwork(p *webresource.Page, network, server int64) error {
	_, err := p.Unit.Tx.ExecContext(p.Unit.Ctx, "INSERT INTO additional_destinations (application_id,standalone_docker_id,server_id) VALUES ($1,$2,$3)", p.Record.ID(), network, server)
	return err
}

func addServer(p *webresource.Page) (*webauth.Response, error) {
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
		return answer(p.Context, nil, *refused)
	}
	if err := placeOn(p, server); err != nil {
		return nil, err
	}
	network, err := webplace.First(p.Unit, "standalone_docker", "id", "id=$1 AND server_id=$2", networkID, server.ID())
	if err != nil {
		return nil, err
	}
	if network == nil {
		return nil, missingID("StandaloneDocker", networkID)
	}
	reason, err := additionalUnavailable(p)
	if err != nil {
		return nil, err
	}
	if reason == "" {
		_, primary, err := primaryNetwork(p)
		if err != nil {
			return nil, err
		}
		reason = proxyMismatch(primary, server)
	}
	if reason != "" {
		return answer(p.Context, nil, toast{Type: "error", Title: title, Text: reason})
	}
	found, err := p.Unit.Exists("additional_destinations WHERE application_id=$1 AND standalone_docker_id=$2", p.Record.ID(), network.ID())
	if err != nil {
		return nil, err
	}
	if !found {
		if err := authorizeServers(p, func(servers []int64) []int64 { return append(servers, server.ID()) }); err != nil {
			return nil, err
		}
		if err := attachNetwork(p, network.ID(), server.ID()); err != nil {
			return nil, err
		}
	}
	return answer(p.Context, nil)
}

// removeServer stops the application on an additional server and removes the server. A server that does not respond is
// removed too, with a warning.
func removeServer(p *webresource.Page) (*webauth.Response, error) {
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
	main, mainServer, err := primaryNetwork(p)
	if err != nil {
		return nil, err
	}
	if mainServer.ID() == serverID && main.ID() == networkID {
		return one("error", "You are trying to remove the main server.", "")
	}
	server, err := teamServer(p, serverID)
	if err != nil {
		return nil, err
	}
	if found, err := attachedNetwork(p, networkID, server.ID()); err != nil {
		return nil, err
	} else if !found {
		return nil, &webauth.Abort{Status: http.StatusNotFound}
	}
	env, err := environment(p.Context)
	if err != nil {
		return nil, err
	}
	ready, err := functional(p, env, server)
	if err != nil {
		return nil, err
	}
	if ready {
		if err := stopContainers(p, env, server); err != nil {
			text, ok := shown(err)
			if !ok {
				return nil, err
			}
			return one("error", "Error", e(text))
		}
	}
	if _, err := p.Unit.Tx.ExecContext(p.Unit.Ctx, "DELETE FROM additional_destinations WHERE application_id=$1 AND server_id=$2 AND standalone_docker_id=$3", p.Record.ID(), serverID, networkID); err != nil {
		return nil, err
	}
	p.Unit.Dispatch(handoff.Job{Class: `App\Events\ApplicationStatusChanged`, Args: handoff.Args{"teamId": p.TeamID}})
	if !ready {
		return one("warning", "Server "+server.Text("name")+" does not respond, so the containers of this application may still run there.", "")
	}
	return p.JSON(http.StatusOK, []any{})
}
