package webresource

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/cloneresource"
	"app/internal/dockerconf"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webplace"
)

func init() {
	AddSection(Section{Routes: []string{"project.application.resource-operations", "project.database.resource-operations", "project.service.resource-operations"},
		Component: "ResourceOperations", Props: operationsProps})
	AddAction(Every, "resource-operations.move", Action("update", moveResource))
	AddAction(Every, "resource-operations.clone", Action("update", cloneResource))
}

func (p *Page) call() *apiwrite.Call {
	return &apiwrite.Call{Unit: p.Unit, R: p.R, P: *p.Unit.Principal()}
}

func operationsProps(p *Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	export := any(nil)
	if member := p.User.TeamByID(p.TeamID); member != nil && member.Admin() {
		export = p.Link("resource-operations.export")
	}
	props := inertia.P("canUpdate", update, "exportUrl", export)
	if !update {
		return props, nil
	}
	host, err := p.destinationHost()
	if err != nil {
		return nil, err
	}
	current, err := cloneresource.DestinationOf(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	if host == nil || current == nil {
		return nil, Unported("the resource has no server")
	}
	servers, builders, err := p.targetServers()
	if err != nil {
		return nil, err
	}
	projects, err := p.targetProjects()
	if err != nil {
		return nil, err
	}
	return append(props, inertia.P(
		"isDev", dockerconf.Dev(),
		"current", inertia.P("projectId", p.Project.ID, "environmentId", p.Environment.ID, "serverId", host.ID, "destinationUuid", current.UUID()),
		"servers", servers,
		"buildServers", builders,
		"projects", projects,
		"urls", inertia.P("clone", p.Link("resource-operations.clone"), "migrate", p.Link("resource-operations.migrate"), "move", p.Link("resource-operations.move")))...), nil
}

func (p *Page) targetServers() (servers, builders []inertia.Props, err error) {
	servers, builders = []inertia.Props{}, []inertia.Props{}
	records, err := p.Unit.List("server", "ctid", "team_id=$1", p.TeamID)
	if err != nil {
		return nil, nil, err
	}
	call := p.call()
	for _, server := range records {
		settings, err := webplace.First(p.Unit, "server_setting", "id", "server_id=$1", server.ID())
		if err != nil {
			return nil, nil, err
		}
		if settings == nil {
			return nil, nil, Unported("a server has no settings")
		}
		if apiwrite.ServerRole(settings) == "build" {
			builders = append(builders, inertia.P("id", server.ID(), "name", server.Text("name")))
			continue
		}
		if err := call.Authorize("placeResource", &apiwrite.Resource{Record: server}); err != nil {
			if _, denied := apiwrite.Failure(err); denied {
				continue
			}
			return nil, nil, err
		}
		host, err := p.hostByID(server.ID())
		if err != nil {
			return nil, nil, err
		}
		destinations := []inertia.Props{}
		for _, kind := range []string{"standalone_docker", "swarm_docker"} {
			found, err := p.Unit.List(kind, "ctid", "server_id=$1", server.ID())
			if err != nil {
				return nil, nil, err
			}
			for _, destination := range found {
				destinations = append(destinations, inertia.P("id", destination.ID(), "uuid", destination.UUID(), "name", destination.Text("name")))
			}
		}
		servers = append(servers, inertia.P("id", host.ID, "name", host.Name, "ip", host.IP, "isFunctional", host.Functional, "destinations", destinations))
	}
	return servers, builders, nil
}

func (p *Page) targetProjects() ([]inertia.Props, error) {
	projects, err := p.Unit.List("project", "LOWER(name)", "team_id=$1", p.TeamID)
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, project := range projects {
		if !p.Access.OpensProject(project.UUID()) {
			continue
		}
		environments, err := p.Unit.List("environment", "ctid", "project_id=$1", project.ID())
		if err != nil {
			return nil, err
		}
		list := []inertia.Props{}
		for _, environment := range environments {
			if p.Access.OpensEnvironment(project.UUID(), environment.UUID()) {
				list = append(list, inertia.P("id", environment.ID(), "name", environment.Text("name")))
			}
		}
		out = append(out, inertia.P("id", project.ID(), "name", project.Text("name"), "environments", list))
	}
	return out, nil
}

// target is ResourceOperationTargets::environment() with its project, for a user who can create resources there.
func (p *Page) target(id int64) (environment *apiwrite.Record, project *apiwrite.Record, err error) {
	if environment, err = webplace.First(p.Unit, "environment", "id", "id=$1", id); err != nil || environment == nil {
		return nil, nil, err
	}
	if project, err = webplace.First(p.Unit, "project", "id", "id=$1 AND team_id=$2", environment.Raw("project_id"), p.TeamID); err != nil || project == nil {
		return nil, nil, err
	}
	if !p.Access.OpensProject(project.UUID()) || !p.Access.OpensEnvironment(project.UUID(), environment.UUID()) {
		return nil, nil, nil
	}
	if !p.Access.Allows("write", project.UUID(), environment.UUID(), "") {
		return nil, nil, refusal("This action is unauthorized.")
	}
	return environment, project, nil
}

// operation answers a refused operation with a toast. Unlike the other toasts, PHP does not escape this text.
func operation(p *Page, redirect string, err error) (*webauth.Response, error) {
	var (
		refused refusal
		invalid *apiwrite.ValidationError
	)
	switch {
	case errors.As(err, &refused):
		return Error(p.Context, string(refused))
	case errors.As(err, &invalid):
		return Error(p.Context, invalid.Message)
	case err != nil:
		if reply, ok := apiwrite.Failure(err); ok {
			if body, _ := reply.Body.(*apiwrite.Map); body != nil {
				return Error(p.Context, apiwrite.String(body.Get("message")))
			}
		}
		return nil, err
	}
	return Toasts(p.Context, inertia.P("redirect", redirect))
}

func (p *Page) operationsURL(project, environment, uuid string) string {
	return p.URL(p.Path("project."+p.Type+".configuration", "project_uuid", project, "environment_uuid", environment, p.Type+"_uuid", uuid)) + "#resource-operations"
}

func moveResource(p *Page) (*webauth.Response, error) {
	in := p.Form()
	if err := invalid(in.Validate(nil, apiwrite.F("environmentId", "required|integer"))); err != nil {
		return nil, err
	}
	environment, project, err := p.target(apiwrite.Int(in.Get("environmentId")))
	if err != nil {
		return operation(p, "", err)
	}
	if environment == nil {
		return Error(p.Context, "Environment not found.")
	}
	owner, err := envvars.OwnerOf(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	if err := owner.AuthorizeMove(project.ID(), environment.UUID(), project.UUID()); err != nil {
		return operation(p, "", err)
	}
	if err := p.set(p.Record, "environment_id", environment.ID()); err != nil {
		return nil, err
	}
	if err := p.save(p.Record); err != nil {
		return nil, err
	}
	return operation(p, p.operationsURL(project.UUID(), environment.UUID(), p.Record.UUID()), nil)
}

// noDestination is the answer for a network of another team, or on a server that cannot host resources.
func (p *Page) noDestination(uuid string) (*webauth.Response, error) {
	found, err := p.Unit.Exists(`(SELECT server_id,uuid FROM standalone_dockers UNION ALL SELECT server_id,uuid FROM swarm_dockers) d
 JOIN servers s ON s.id=d.server_id WHERE d.uuid=$1 AND s.team_id=$2 AND s.deleted_at IS NULL`, uuid, p.TeamID)
	if err != nil {
		return nil, err
	}
	if found {
		return Error(p.Context, "The selected server cannot host resources.")
	}
	return Error(p.Context, "Destination not found.")
}

var cloners = map[string]func(*apiwrite.Unit, cloneresource.Request) (*apiwrite.Record, error){
	"application": cloneresource.Application, "database": cloneresource.Database, "service": cloneresource.Service,
}

func cloneResource(p *Page) (*webauth.Response, error) {
	in := p.Form()
	if err := invalid(in.Validate(nil, apiwrite.F("destinationUuid", "required|string"), apiwrite.F("environmentId", "nullable|integer"),
		apiwrite.F("cloneVolumeData", "boolean"))); err != nil {
		return nil, err
	}
	if in.Boolean("cloneVolumeData", false) {
		return nil, Unported("Go does not clone volume data for a page yet")
	}
	target := apiwrite.Int(in.Get("environmentId"))
	if !in.Filled("environmentId") {
		target = p.Environment.ID
	}
	environment, project, err := p.target(target)
	if err != nil {
		return operation(p, "", err)
	}
	if environment == nil {
		return Error(p.Context, "Environment not found.")
	}
	if environment.ID() != p.Environment.ID {
		owner, err := envvars.OwnerOf(p.Unit, p.Record)
		if err != nil {
			return nil, err
		}
		if err := owner.AuthorizeMove(project.ID(), environment.UUID(), project.UUID()); err != nil {
			return operation(p, "", err)
		}
	}
	call := p.call()
	to, err := cloneresource.FindDestination(call, in.Text("destinationUuid"))
	if err != nil {
		return nil, err
	}
	if to == nil {
		return p.noDestination(in.Text("destinationUuid"))
	}
	if err := call.Authorize("placeResource", &apiwrite.Resource{Record: to.Server}); err != nil {
		return operation(p, "", err)
	}
	from, err := cloneresource.DestinationOf(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	if from == nil {
		return nil, Unported("the resource has no destination")
	}
	if err := p.Unit.Audit("ui.resource.clone_started", apiwrite.M("team_id", p.TeamID, "resource_uuid", p.Record.UUID(), "resource_name", p.Record.Get("name"),
		"resource_type", p.model().Model, "destination_uuid", to.UUID(), "environment_id", environment.ID())); err != nil {
		return nil, err
	}
	clone, err := cloners[p.Type](p.Unit, cloneresource.Request{Team: p.TeamID, TeamWide: call.P.Allows("write", "", "", ""), Source: p.Record, From: from.Server, Destination: to, Unmanaged: true, Environment: environment.ID()})
	if _, refused := apiwrite.Failure(err); refused || errors.As(err, new(*cloneresource.VolumeError)) {
		return nil, Unported("PHP keeps the rows of a clone that stops halfway")
	}
	if err != nil {
		return nil, err
	}
	return operation(p, p.operationsURL(project.UUID(), environment.UUID(), clone.UUID()), nil)
}
