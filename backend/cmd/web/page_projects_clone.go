package main

import (
	"errors"
	"net/http"
	"slices"

	"app/internal/apiwrite"
	"app/internal/cloneresource"
	composephp "app/internal/compose/php"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.clone-me", clonePage)
		app.Handle("project.clone-me.store", cloneEnvironment)
	})
}

// callIn is the call of the user in the current team, for the policies of the API.
func callIn(c *webauth.Context, u *apiwrite.Unit) *apiwrite.Call {
	return &apiwrite.Call{Unit: u, R: c.R, P: *u.Principal()}
}

// hostServers are the servers of the current team where the user can place resources, by ID.
func hostServers(c *webauth.Context, u *apiwrite.Unit) ([]*apiwrite.Record, error) {
	servers, err := u.List("server", "id", "team_id=$1", c.Team.ID)
	if err != nil {
		return nil, err
	}
	out := []*apiwrite.Record{}
	for _, server := range servers {
		settings, err := u.ServerSettings(server.ID())
		if err != nil {
			return nil, err
		}
		if settings == nil || apiwrite.ServerRole(settings) == "build" {
			continue
		}
		if err := callIn(c, u).Authorize("placeResource", &apiwrite.Resource{Record: server}); apiwrite.IsDenied(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, server)
	}
	return out, nil
}

// serverNetworks are the destinations of a server.
func serverNetworks(u *apiwrite.Unit, server *apiwrite.Record) ([]*apiwrite.Record, error) {
	networks, err := u.List("standalone_docker", "id", "server_id=$1", server.ID())
	if err != nil {
		return nil, err
	}
	swarms, err := u.List("swarm_docker", "id", "server_id=$1", server.ID())
	return append(networks, swarms...), err
}

// clonable are the resources of an environment in the order of CloneEnvironment: applications, databases, services.
func clonable(u *apiwrite.Unit, environment int64) (applications, databases, services []*apiwrite.Record, err error) {
	for _, table := range canvasTables {
		list, err := u.List(recordKind(table), "id", "environment_id=$1", environment)
		if err != nil {
			return nil, nil, nil, err
		}
		switch table {
		case "applications":
			applications = list
		case "services":
			services = list
		default:
			databases = append(databases, list...)
		}
	}
	return applications, databases, services, nil
}

func clonePage(c *webauth.Context) (*webauth.Response, error) {
	p, err := findPlace(c, false)
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := placeBreadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	destinations, resources := []inertia.Props{}, []inertia.Props{}
	err = c.Write(func(u *apiwrite.Unit) error {
		servers, err := hostServers(c, u)
		if err != nil {
			return err
		}
		for _, server := range servers {
			networks, err := serverNetworks(u, server)
			if err != nil {
				return err
			}
			for _, network := range networks {
				destinations = append(destinations, inertia.P("uuid", network.UUID(), "name", network.Get("name"), "serverName", server.Get("name")))
			}
		}
		applications, databases, services, err := clonable(u, p.environment.id)
		if err != nil {
			return err
		}
		for _, group := range []struct {
			label string
			list  []*apiwrite.Record
		}{{"Application", applications}, {"Database", databases}, {"Service", services}} {
			slices.SortStableFunc(group.list, func(a, b *apiwrite.Record) int { return phpvalue.Compare(a.Text("name"), b.Text("name")) })
			for _, r := range group.list {
				description := r.Get("description")
				if !apiwrite.Bool(description) {
					description = nil
				}
				resources = append(resources, inertia.P("name", r.Get("name"), "type", group.label, "description", description))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c.Render("Project/Clone", inertia.P("title", webshell.Limit(p.project.name, 10)+" > Clone | Coolify", "project", inertia.P("name", p.project.name),
		"environment", inertia.P("name", p.environment.name), "newName", composephp.Slug(cloneresource.CloneName(p.project.name, uuid)), "destinations", destinations,
		"resources", resources, "cloneUrl", c.Path("project.clone-me.store", p.params()...), "breadcrumbs", breadcrumbs))
}

// cloneEnvironment copies the resources into a new environment, or into a new project with an environment of that name.
func cloneEnvironment(c *webauth.Context) (*webauth.Response, error) {
	wanted := c.Params["environment_uuid"]
	delete(c.Params, "environment_uuid")
	p, err := findPlace(c, true)
	if err != nil {
		return nil, err
	}
	environments, err := openEnvironments(c, p)
	if err != nil {
		return nil, err
	}
	if at := slices.IndexFunc(environments, func(e environment) bool { return e.uuid == wanted }); at >= 0 {
		p.environment = &environments[at]
	}
	// The policies and the audit use the team of the project, which can differ from the team of the session.
	c.Team = c.User.TeamByID(p.team)
	clone := &environmentClone{place: p, c: c, in: c.Form()}
	if err = clone.check(); err == nil {
		err = c.Write(func(u *apiwrite.Unit) error { return u.InTransaction(func() error { return clone.run(u) }) })
	}
	if err != nil {
		var volume *cloneresource.VolumeError
		if errors.As(err, &volume) {
			err = webshell.PlainText(volume.Message)
		}
		text, err := webshell.ErrorText(c, err)
		if err != nil {
			return nil, err
		}
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", text))
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("project.resource.index", "project_uuid", clone.project, "environment_uuid", clone.environmentUUID)))
}

type environmentClone struct {
	c  *webauth.Context
	in apiwrite.Input
	*place
	name, kind, destination string
	volumes                 bool
	// The project and the environment of the clones.
	project, environmentUUID string
}

// check authorizes and validates the clone. Its audit event stays, also when the clone fails.
func (e *environmentClone) check() error {
	if !e.access.Allows("write", e.place.project.uuid, "", "") {
		return webauth.Forbidden
	}
	messages := apiwrite.MessagesOf("nameMessages()")
	messages["selectedDestination"] = "Please select a server & destination."
	messages["newName.required"] = "Please enter a name for the new project or environment."
	if errs := e.in.Validate(messages, apiwrite.F("selectedDestination", "required"), apiwrite.F("newName", apiwrite.RulesOf("nameRules()")...)); errs.Any() {
		return webauth.Errors(errs)
	}
	var isText bool
	e.destination, isText = e.in.Get("selectedDestination").(string)
	e.kind, _ = e.in.Get("type").(string)
	if e.kind != "environment" && e.kind != "project" || !isText {
		return webshell.PlainText("Invalid clone request.")
	}
	if e.kind == "project" && !e.access.Allows("write", "", "", "") {
		return &webauth.Abort{Status: http.StatusForbidden, Message: "You are not allowed to create projects in this team."}
	}
	if e.environment == nil {
		return webshell.PlainText("Environment not found.")
	}
	e.name, e.volumes = e.in.Text("newName"), e.in.Boolean("cloneVolumeData", false)
	return e.c.Write(func(u *apiwrite.Unit) error {
		applications, databases, services, err := clonable(u, e.environment.id)
		if err != nil {
			return err
		}
		if e.volumes {
			for _, source := range slices.Concat(applications, databases, services) {
				if !e.access.Allows("deploy", e.place.project.uuid, e.environment.uuid, source.UUID()) {
					return webauth.Forbidden
				}
			}
		}
		call := callIn(e.c, u)
		destination, err := cloneresource.FindDestination(call, e.destination)
		if err != nil {
			return err
		}
		if destination == nil {
			return webshell.PlainText("Destination not found.")
		}
		if err := call.Authorize("placeResource", &apiwrite.Resource{Record: destination.Server}); err != nil {
			return err
		}
		return u.Audit("ui.project.clone_started", apiwrite.M("team_id", e.team, "project_uuid", e.place.project.uuid, "project_name", e.place.project.name,
			"clone_type", e.kind, "new_name", e.name, "destination_uuid", destination.UUID()))
	})
}

// target makes the project and the environment of the clones.
func (e *environmentClone) target(u *apiwrite.Unit) (environment *apiwrite.Record, err error) {
	name, owner := e.name, e.place.project.id
	e.project = e.place.project.uuid
	if e.kind == "project" {
		taken, err := u.Exists("projects WHERE team_id=$1 AND name=$2", e.team, e.name)
		if err != nil {
			return nil, err
		}
		if taken {
			return nil, webshell.PlainText("Project with the same name already exists.")
		}
		project, err := u.Create("project", apiwrite.M("name", e.name, "team_id", e.team, "description", deref(e.place.project.description)+" (clone)"))
		if err != nil {
			return nil, err
		}
		e.project, owner, name = project.UUID(), project.ID(), e.environment.name
	}
	found, err := u.List("environment", "id", "project_id=$1 AND name=$2", owner, name)
	if err != nil {
		return nil, err
	}
	switch {
	case len(found) == 0:
		uuid, err := apiwrite.NewPublicID()
		if err != nil {
			return nil, err
		}
		return u.Create("environment", apiwrite.M("name", name, "uuid", uuid, "project_id", owner))
	case e.kind == "environment":
		return nil, webshell.PlainText("Environment with the same name already exists.")
	}
	return found[0], nil
}

func (e *environmentClone) run(u *apiwrite.Unit) error {
	type source struct {
		clone   func(*apiwrite.Unit, cloneresource.Request) (*apiwrite.Record, error)
		request cloneresource.Request
	}
	applications, databases, services, err := clonable(u, e.environment.id)
	if err != nil {
		return err
	}
	destination, err := cloneresource.FindDestination(callIn(e.c, u), e.destination)
	if err != nil {
		return err
	}
	if destination == nil {
		return webshell.PlainText("Destination not found.")
	}
	var sources []source
	wide := e.access.Allows("write", "", "", "")
	// The checks run commands on the server, which ends a transaction. So they come before the first change.
	for i, list := range [][]*apiwrite.Record{applications, databases, services} {
		for _, record := range list {
			own, err := cloneresource.DestinationOf(u, record)
			if err != nil {
				return err
			}
			r := cloneresource.Request{Team: e.team, TeamWide: wide, Source: record, CopyData: e.volumes, Destination: destination, Unmanaged: true, VolumesChecked: true}
			if own != nil {
				r.From = own.Server
			}
			clone := cloneresource.Application
			if i > 0 {
				r.Name, clone = record.Text("name"), cloneresource.Database
			}
			if i == 2 {
				clone = cloneresource.Service
			} else {
				volumes, err := cloneresource.Volumes(u, record)
				if err != nil {
					return err
				}
				if err := cloneresource.EnsureVolumes(u, volumes, r.From, destination.Server); err != nil {
					return err
				}
			}
			sources = append(sources, source{clone, r})
		}
	}
	environment, err := e.target(u)
	if err != nil {
		return err
	}
	e.environmentUUID = environment.UUID()
	for _, s := range sources {
		s.request.Environment = environment.ID()
		if _, err := s.clone(u, s.request); err != nil {
			return err
		}
	}
	return nil
}
