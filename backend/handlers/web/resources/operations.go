package resources

import (
	"errors"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/cloneresource"
	"app/internal/config"
	"app/internal/envvars"
	"app/internal/export"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/models"
)

// ResourceOperations is the section "Resource Operations".
var ResourceOperations = Section{Component: "ResourceOperations", Props: operationsProps}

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
		return nil, errors.New("the resource has no server")
	}
	servers, builders, err := p.targetServers()
	if err != nil {
		return nil, err
	}
	projects, err := p.targetProjects()
	if err != nil {
		return nil, err
	}
	restricted, err := cloneresource.RestrictedSources(p.Unit, p.Record, p.TeamID)
	if err != nil {
		return nil, err
	}
	return append(props, inertia.P(
		"restrictedSources", restricted,
		"isDev", config.Get().Local(),
		"current", inertia.P("projectId", p.Project.ID, "environmentId", p.Environment.ID, "serverId", host.ID, "destinationUuid", current.UUID()),
		"servers", servers,
		"buildServers", builders,
		"projects", projects,
		"urls", inertia.P("clone", p.Link("resource-operations.clone"), "migrate", p.Link("resource-operations.migrate"), "move", p.Link("resource-operations.move")))...), nil
}

func (p *Page) targetServers() (servers, builders []inertia.Props, err error) {
	servers, builders = []inertia.Props{}, []inertia.Props{}
	records, err := models.ListOwnedRecords[models.Server](p.Unit, p.TeamID, "ctid", "true")
	if err != nil {
		return nil, nil, err
	}
	ids := []int64{}
	for _, server := range records {
		ids = append(ids, server.ID())
	}
	settings, err := models.RelatedMany[models.ServerSetting](p.Unit.Ctx, "id", "server_id", ids)
	if err != nil {
		return nil, nil, err
	}
	call := p.call()
	for _, server := range records {
		own := settings[server.ID()]
		if len(own) == 0 {
			return nil, nil, errors.New("a server has no settings")
		}
		if own[0].EffectiveRole() == "build" {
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
	projects, err := models.ListOwned[models.Project](p.Unit.Ctx, p.TeamID, "LOWER(name)", "true")
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, project := range projects {
		ids = append(ids, project.ID)
	}
	environments, err := models.RelatedMany[models.Environment](p.Unit.Ctx, "ctid", "project_id", ids)
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, project := range projects {
		if !p.Access.OpensProject(project.UUID) {
			continue
		}
		list := []inertia.Props{}
		for _, environment := range environments[project.ID] {
			if p.Access.OpensEnvironment(project.UUID, environment.UUID) {
				list = append(list, inertia.P("id", environment.ID, "name", environment.Name))
			}
		}
		out = append(out, inertia.P("id", project.ID, "name", project.Name, "environments", list))
	}
	return out, nil
}

// target is ResourceOperationTargets::environment() with its project, for a user who can create resources there.
func (p *Page) target(id int64) (environment *models.Environment, project *models.Project, err error) {
	if environment, err = models.Find[models.Environment](p.Unit.Ctx, id); err != nil || environment == nil {
		return nil, nil, err
	}
	if project, err = models.FirstOwned[models.Project](p.Unit.Ctx, p.TeamID, "", "id=$2", environment.ProjectID); err != nil || project == nil {
		return nil, nil, err
	}
	if !p.Access.OpensProject(project.UUID) || !p.Access.OpensEnvironment(project.UUID, environment.UUID) {
		return nil, nil, nil
	}
	if !p.Access.Allows("write", project.UUID, environment.UUID, "") {
		return nil, nil, webauth.Refusal("This action is unauthorized.")
	}
	return environment, project, nil
}

// operation answers a refused operation with a toast. Unlike the other toasts, PHP does not escape this text. The rows that
// the operation wrote before it stay, because PHP has no transaction here.
func operation(p *Page, redirect string, err error) (*webauth.Response, error) {
	if err == nil {
		return Toasts(p.Context, inertia.P("redirect", redirect))
	}
	if volume, ok := errors.AsType[*cloneresource.VolumeError](err); ok {
		return Error(p.Context, volume.Message)
	}
	if text, ok := caught(err); ok {
		return Error(p.Context, text)
	}
	if reply, ok := apiwrite.Failure(err); ok {
		if body, _ := reply.Body.(*apiwrite.Map); body != nil {
			return Error(p.Context, apiwrite.String(body.Get("message")))
		}
	}
	return nil, err
}

func (p *Page) operationsURL(project, environment, uuid string) string {
	return p.URL(p.Path("project."+p.Type+".configuration", "project_uuid", project, "environment_uuid", environment, p.Type+"_uuid", uuid)) + "#resource-operations"
}

func MoveResource(p *Page) (*webauth.Response, error) {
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
	if err := owner.AuthorizeMove(project.ID, environment.UUID, project.UUID); err != nil {
		return operation(p, "", err)
	}
	if blocker, err := cloneresource.MoveBlocker(p.Unit, p.Record, p.TeamID, environment.ID); err != nil {
		return nil, err
	} else if blocker != "" {
		return Error(p.Context, blocker)
	}
	if err := p.set(p.Record, "environment_id", environment.ID); err != nil {
		return nil, err
	}
	if err := p.save(p.Record); err != nil {
		return nil, err
	}
	return operation(p, p.operationsURL(project.UUID, environment.UUID, p.Record.UUID()), nil)
}

// destination is ResourceOperationTargets::destination(). A refusal is the answer.
func (p *Page) destination(uuid string) (*cloneresource.Destination, *webauth.Response, error) {
	call := p.call()
	to, err := cloneresource.FindDestination(call, uuid)
	if err != nil {
		return nil, nil, err
	}
	if to == nil {
		refused, err := Error(p.Context, "Destination not found.")
		return nil, refused, err
	}
	if err := cloneresource.AuthorizePlacement(call, to.Server); err != nil {
		refused, err := operation(p, "", err)
		return nil, refused, err
	}
	return to, nil, nil
}

// noServer is what PHP says about a resource whose destination does not exist anymore.
const noServer = `Attempt to read property "server" on null`

var cloners = map[string]func(*apiwrite.Unit, cloneresource.Request) (*apiwrite.Record, error){
	"application": cloneresource.Application, "database": cloneresource.Database, "service": cloneresource.Service,
}

func CloneResource(p *Page) (*webauth.Response, error) {
	in := p.Form()
	if err := invalid(in.Validate(nil, apiwrite.F("destinationUuid", "required|string"), apiwrite.F("environmentId", "nullable|integer"),
		apiwrite.F("cloneVolumeData", "boolean"))); err != nil {
		return nil, err
	}
	copyData := in.Boolean("cloneVolumeData", false)
	if copyData {
		// The copy stops and starts the source.
		if err := p.Authorize("deploy"); err != nil {
			return operation(p, "", err)
		}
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
	if environment.ID != p.Environment.ID {
		owner, err := envvars.OwnerOf(p.Unit, p.Record)
		if err != nil {
			return nil, err
		}
		if err := owner.AuthorizeMove(project.ID, environment.UUID, project.UUID); err != nil {
			return operation(p, "", err)
		}
	}
	to, refused, err := p.destination(in.Text("destinationUuid"))
	if to == nil {
		return refused, err
	}
	from, err := cloneresource.DestinationOf(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	source := (*models.Server)(nil)
	if from != nil {
		source = from.Server
	}
	if err := p.Unit.Audit("ui.resource.clone_started", apiwrite.M("team_id", p.TeamID, "resource_uuid", p.Record.UUID(), "resource_name", p.Record.Get("name"),
		"resource_type", p.Record.Ref().Model, "destination_uuid", to.UUID(), "environment_id", environment.ID)); err != nil {
		return nil, err
	}
	if p.Type == "database" {
		// The clones of an application do this themselves, and a service has only volumes of its parts.
		volumes, err := cloneresource.Volumes(p.Unit, p.Record)
		if err == nil {
			err = cloneresource.EnsureVolumes(p.Unit, volumes, source, to.Server)
		}
		if errors.Is(err, cloneresource.ErrNoServer) {
			return Error(p.Context, noServer)
		}
		if err != nil {
			return operation(p, "", err)
		}
	}
	clone, err := cloners[p.Type](p.Unit, cloneresource.Request{Team: p.TeamID, TeamWide: p.Access.Allows("write", "", "", ""), Source: p.Record, From: source,
		CopyData: copyData, Destination: to, Unmanaged: true, Environment: environment.ID})
	if errors.Is(err, cloneresource.ErrNoServer) && from == nil {
		return Error(p.Context, noServer)
	}
	if err != nil {
		return operation(p, "", err)
	}
	return operation(p, p.operationsURL(project.UUID, environment.UUID, clone.UUID()), nil)
}

// MigrateResource moves the resource to another server of the team. It stays in its environment.
func MigrateResource(p *Page) (*webauth.Response, error) {
	in := p.Form()
	if err := invalid(in.Validate(nil, apiwrite.F("destinationUuid", "required|string"), apiwrite.F("migrateVolumeData", "boolean"))); err != nil {
		return nil, err
	}
	to, refused, err := p.destination(in.Text("destinationUuid"))
	if to == nil {
		return refused, err
	}
	if !config.Get().Local() {
		return Error(p.Context, "Resource migration is only available in development mode.")
	}
	from, err := cloneresource.DestinationOf(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	result, err := cloneresource.Migrate(p.Unit, p.Record, from, to, in.Boolean("migrateVolumeData", true))
	if err != nil {
		return operation(p, "", err)
	}
	return Toasts(p.Context, inertia.P("redirect", p.operationsURL(p.Project.UUID, p.Environment.UUID, p.Record.UUID())), Toast{"success", "Success", result.Message})
}

// ExportResource answers the coolify.json file of the resource.
func ExportResource(p *Page) (*webauth.Response, error) {
	if member := p.User.TeamByID(p.TeamID); member == nil || !member.Admin() {
		return nil, &webauth.Abort{Status: http.StatusForbidden, Message: "Only a team admin can do this."}
	}
	file, err := export.NewReader(p.Unit.Ctx, p.Unit.Tx, p.Unit.Crypt, config.Get().Paths.Root).Resource(p.Environment.ID, p.Record.UUID(), p.call().P)
	if err != nil {
		return nil, err
	}
	text, err := export.Text(file)
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("file", string(text)))
}
