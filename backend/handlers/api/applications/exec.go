package applications

import (
	"regexp"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/internal/terminalapi"
	"app/models"
)

var containerName = regexp.MustCompile(`\A[a-zA-Z0-9][a-zA-Z0-9._-]*\z`)

// terminalTarget is a running container of the application.
type terminalTarget struct {
	server    *stopping.Server
	container string
}

func (t terminalTarget) json() *apiwrite.Map {
	return apiwrite.M("server_uuid", t.server.UUID, "container", t.container)
}

// Exec is execute_command(): it runs a shell command in a container of the
// application. The route needs a token with the terminal ability, which only
// admins can create, and the application must be visible to it.
func Exec(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("command", "required", "string", "max:20000", `not_regex:/\x00/`),
		apiwrite.F("timeout", "integer|nullable|min:1|max:10"), apiwrite.F("container", "string|nullable|max:255"),
		apiwrite.F("server_uuid", "string|nullable|max:255"), apiwrite.F("pull_request_id", "integer|nullable|min:0"),
	).Extra(in, "command", "timeout", "container", "server_uuid", "pull_request_id")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	app, err := c.Find("application", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	target, refused, err := resolveTarget(c, app, in)
	if err != nil || refused != nil {
		return refused, err
	}
	timeout := apiwrite.Int(in.Get("timeout"))
	if timeout == 0 {
		timeout = terminalapi.DefaultTimeout
	}
	command := "docker exec " + remote.Quote(target.container) + " " + terminalapi.WithRemoteTimeout(in.Text("command"), timeout, "sh")
	if target.server.IsNonRoot() {
		command = "sudo " + command
	}
	// The discovery already counted this request for the rate limit of the server.
	result, busy, err := terminalapi.Run(c, target.server.Server.Server, command, timeout)
	if busy != nil {
		return busy, nil
	}
	reply, code, err := terminalapi.Reply(result, err, timeout)
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.application.command.executed", auditContext(c, app, "server_uuid", target.server.UUID, "container", target.container, "exit_code", code)); err != nil {
		return nil, err
	}
	return reply, nil
}

// resolveTarget is resolveApplicationTerminalTarget(). It finds the containers
// by the labels of the application, so a container name of the request selects
// only one of them.
func resolveTarget(c *apiwrite.Call, app *apiwrite.Resource, in apiwrite.Input) (*terminalTarget, *apiwrite.Response, error) {
	refuse := func(status int, body *apiwrite.Map) (*terminalTarget, *apiwrite.Response, error) {
		return nil, nil, apiwrite.Fail(status, body)
	}
	wanted := in.Text("container")
	if wanted != "" && !containerName.MatchString(wanted) {
		return refuse(422, apiwrite.M("message", "Invalid container name."))
	}
	servers, err := terminalServers(c, app)
	if err != nil {
		return nil, nil, err
	}
	if uuid := in.Text("server_uuid"); uuid != "" {
		var named []*stopping.Server
		for _, server := range servers {
			if server.UUID == uuid {
				named = append(named, server)
			}
		}
		if servers = named; len(servers) == 0 {
			return refuse(404, apiwrite.M("message", "Server not found for this application."))
		}
	}
	docker := make([]*stopping.Server, 0, len(servers))
	for _, server := range servers {
		if !server.IsSwarm() {
			docker = append(docker, server)
		}
	}
	if len(servers) > 0 && len(docker) == 0 {
		return refuse(422, apiwrite.M("message", "The terminal API does not support Docker Swarm applications."))
	}

	everyPullRequest, pullRequest := !in.Filled("pull_request_id"), apiwrite.Int(in.Get("pull_request_id"))
	var running, matching []terminalTarget
	disabled := 0
	for _, server := range docker {
		off, err := terminalDisabled(c, server.ID)
		if err != nil {
			return nil, nil, err
		}
		if off {
			disabled++
			continue
		}
		if reply, err := terminalapi.RateLimit(c, server.UUID); reply != nil || err != nil {
			return nil, reply, err
		}
		var containers []stopping.Container
		busy, err := terminalapi.InSlot(c, server.UUID, terminalapi.DefaultTimeout, func() (err error) {
			containers, err = stopping.Deps{Env: &serverstate.Env{Remote: c.Remote}}.ApplicationContainers(c.Ctx, server, app.UUID(), pullRequest, everyPullRequest)
			return err
		})
		if busy != nil || err != nil {
			return nil, busy, err
		}
		for _, container := range containers {
			if container.State != "running" {
				continue
			}
			target := terminalTarget{server, container.Names}
			running = append(running, target)
			if container.Names == wanted {
				matching = append(matching, target)
			}
		}
	}
	list := func(targets []terminalTarget) []any {
		out := []any{}
		for _, target := range targets {
			out = append(out, target.json())
		}
		return out
	}
	switch {
	case len(running) == 0 && len(docker) > 0 && disabled == len(docker):
		return refuse(403, apiwrite.M("message", "Terminal access is disabled on this server."))
	case len(running) == 0:
		return refuse(404, apiwrite.M("message", "No running application containers found."))
	case wanted != "" && len(matching) == 0:
		return refuse(404, apiwrite.M("message", "Container not found for this application."))
	case wanted != "" && len(matching) > 1:
		return refuse(422, apiwrite.M("message", "Multiple servers contain this container. Specify a server_uuid.", "containers", list(matching)))
	case wanted != "":
		return &matching[0], nil, nil
	case len(running) > 1:
		return refuse(422, apiwrite.M("message", "Multiple running containers found. Specify a container.", "containers", list(running)))
	}
	return &running[0], nil, nil
}

// terminalServers are the servers of the team that run the application: the
// primary one first.
func terminalServers(c *apiwrite.Call, app *apiwrite.Resource) ([]*stopping.Server, error) {
	model, err := models.Of[models.Application](app.Record)
	if err != nil {
		return nil, err
	}
	primary, err := application.ServerOf(c.Unit, model)
	if err != nil {
		return nil, err
	}
	first := int64(-1)
	if primary != nil {
		first = primary.ID
	}
	found, err := models.PluckOwned[models.Server, int64](c.Ctx, c.P.TeamID, "id", "id<>$2,id", "(id=$2 OR id IN (SELECT server_id FROM additional_destinations WHERE application_id=$3))", first, app.ID())
	if err != nil {
		return nil, err
	}
	servers := make([]*stopping.Server, 0, len(found))
	for _, id := range found {
		server, err := stopping.LoadServer(c.Ctx, c.DB, id, false)
		if err != nil {
			return nil, err
		}
		if server != nil {
			servers = append(servers, server)
		}
	}
	return servers, nil
}

func terminalDisabled(c *apiwrite.Call, id int64) (bool, error) {
	server, err := models.Find[models.Server](c.Ctx, id)
	if err != nil || server == nil {
		return true, err
	}
	settings, err := models.First[models.ServerSetting](c.Ctx, "id", "server_id=$1", id)
	if err != nil || settings == nil {
		return true, err
	}
	return terminalapi.Disabled(settings, server.IsTransferredAway()), nil
}
