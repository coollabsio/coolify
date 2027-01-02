package projects

import (
	"errors"
	"net/http"
	"slices"

	"app/internal/apiwrite"
	"app/internal/cloneresource"
	composephp "app/internal/compose/php"
	"app/internal/inertia"
	"app/internal/newresource"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/teamresources"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// clonable are the resources of an environment in the order of CloneEnvironment: applications, databases, services.
func clonable(u *apiwrite.Unit, environment int64) (applications, databases, services []*apiwrite.Record, err error) {
	for _, table := range teamresources.Tables {
		list, err := u.List(teamresources.RecordKind(table), "id", "environment_id=$1", environment)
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

func Clone(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, false)
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := places.Breadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	omitted := []string{}
	destinations, resources := []inertia.Props{}, []inertia.Props{}
	err = c.Write(func(u *apiwrite.Unit) error {
		servers, err := newresource.PlaceableServers(c, u)
		if err != nil {
			return err
		}
		for _, server := range servers {
			networks, err := newresource.Networks(u, server.ID)
			if err != nil {
				return err
			}
			for _, network := range networks {
				destinations = append(destinations, inertia.P("uuid", network.UUID(), "name", network.Get("name"), "serverName", server.Name))
			}
		}
		applications, databases, services, err := clonable(u, p.Environment.ID)
		if err != nil {
			return err
		}
		if p.Access.Allows("write", p.Project.UUID, "", "") {
			omitted, err = cloneresource.OmittedSources(u, p.Team, applications, databases, services)
			if err != nil {
				return err
			}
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
	return c.Render("Project/Clone", inertia.P("title", phpvalue.Shorten(p.Project.Name, 10)+" > Clone | Coolify", "project", inertia.P("name", p.Project.Name),
		"environment", inertia.P("name", p.Environment.Name), "newName", composephp.Slug(cloneresource.CloneName(p.Project.Name, uuid)), "destinations", destinations,
		"resources", resources, "omittedSources", omitted, "cloneUrl", c.Path("project.clone-me.store", p.Params()...), "breadcrumbs", breadcrumbs))
}

// StoreClone copies the resources into a new environment, or into a new project with an environment of that name.
func StoreClone(c *webauth.Context) (*webauth.Response, error) {
	wanted := c.Params["environment_uuid"]
	delete(c.Params, "environment_uuid")
	p, err := places.Find(c, true)
	if err != nil {
		return nil, err
	}
	environments, err := places.OpenEnvironments(c, p)
	if err != nil {
		return nil, err
	}
	if at := slices.IndexFunc(environments, func(e places.Environment) bool { return e.UUID == wanted }); at >= 0 {
		p.Environment = &environments[at]
	}
	// The policies and the audit use the team of the project, which can differ from the team of the session.
	c.Team = c.User.TeamByID(p.Team)
	clone := &environmentClone{Place: p, c: c, in: c.Form()}
	if err = clone.check(); err == nil {
		err = c.Write(func(u *apiwrite.Unit) error { return u.InTransaction(func() error { return clone.run(u) }) })
	}
	if err != nil {
		var volume *cloneresource.VolumeError
		if errors.As(err, &volume) {
			err = webauth.Refusal(volume.Message)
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
	*places.Place
	name, kind, destination string
	volumes                 bool
	// The project and the environment of the clones.
	project, environmentUUID string
}

// check authorizes and validates the clone. Its audit event stays, also when the clone fails.
func (e *environmentClone) check() error {
	if !e.Access.Allows("write", e.Place.Project.UUID, "", "") {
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
		return webauth.Refusal("Invalid clone request.")
	}
	if e.kind == "project" && !e.Access.Allows("write", "", "", "") {
		return &webauth.Abort{Status: http.StatusForbidden, Message: "You are not allowed to create projects in this team."}
	}
	if e.Environment == nil {
		return webauth.Refusal("Environment not found.")
	}
	e.name, e.volumes = e.in.Text("newName"), e.in.Boolean("cloneVolumeData", false)
	return e.c.Write(func(u *apiwrite.Unit) error {
		applications, databases, services, err := clonable(u, e.Environment.ID)
		if err != nil {
			return err
		}
		if e.volumes {
			for _, source := range slices.Concat(applications, databases, services) {
				if !e.Access.Allows("deploy", e.Place.Project.UUID, e.Environment.UUID, source.UUID()) {
					return webauth.Forbidden
				}
			}
		}
		call := newresource.Call(e.c, u)
		destination, err := cloneresource.FindDestination(call, e.destination)
		if err != nil {
			return err
		}
		if destination == nil {
			return webauth.Refusal("Destination not found.")
		}
		if err := cloneresource.AuthorizePlacement(call, destination.Server); err != nil {
			return err
		}
		return u.Audit("ui.project.clone_started", apiwrite.M("team_id", e.Team, "project_uuid", e.Place.Project.UUID, "project_name", e.Place.Project.Name,
			"clone_type", e.kind, "new_name", e.name, "destination_uuid", destination.UUID()))
	})
}

// target makes the project and the environment of the clones.
func (e *environmentClone) target(u *apiwrite.Unit) (environment *models.Environment, err error) {
	name, owner := e.name, e.Place.Project.ID
	e.project = e.Place.Project.UUID
	if e.kind == "project" {
		taken, err := models.ExistsOwned[models.Project](u.Ctx, e.Team, "name=$2", e.name)
		if err != nil {
			return nil, err
		}
		if taken {
			return nil, webauth.Refusal("Project with the same name already exists.")
		}
		project, err := models.Create[models.Project](u.Ctx, apiwrite.M("name", e.name, "team_id", e.Team, "description", phpvalue.OrEmpty(e.Place.Project.Description)+" (clone)"))
		if err != nil {
			return nil, err
		}
		e.project, owner, name = project.UUID, project.ID, e.Environment.Name
	}
	found, err := models.List[models.Environment](u.Ctx, "id", "project_id=$1 AND name=$2", owner, name)
	if err != nil {
		return nil, err
	}
	switch {
	case len(found) == 0:
		uuid, err := apiwrite.NewPublicID()
		if err != nil {
			return nil, err
		}
		return models.Create[models.Environment](u.Ctx, apiwrite.M("name", name, "uuid", uuid, "project_id", owner))
	case e.kind == "environment":
		return nil, webauth.Refusal("Environment with the same name already exists.")
	}
	return found[0], nil
}

func (e *environmentClone) run(u *apiwrite.Unit) error {
	type source struct {
		clone   func(*apiwrite.Unit, cloneresource.Request) (*apiwrite.Record, error)
		request cloneresource.Request
	}
	applications, databases, services, err := clonable(u, e.Environment.ID)
	if err != nil {
		return err
	}
	destination, err := cloneresource.FindDestination(newresource.Call(e.c, u), e.destination)
	if err != nil {
		return err
	}
	if destination == nil {
		return webauth.Refusal("Destination not found.")
	}
	var sources []source
	wide := e.Access.Allows("write", "", "", "")
	// The checks run commands on the server, which ends a transaction. So they come before the first change.
	for i, list := range [][]*apiwrite.Record{applications, databases, services} {
		for _, record := range list {
			own, err := cloneresource.DestinationOf(u, record)
			if err != nil {
				return err
			}
			r := cloneresource.Request{Team: e.Team, TeamWide: wide, Source: record, CopyData: e.volumes, Destination: destination, Unmanaged: true, VolumesChecked: true}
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
	e.environmentUUID = environment.UUID
	for _, s := range sources {
		s.request.Environment = environment.ID
		if _, err := s.clone(u, s.request); err != nil {
			return err
		}
	}
	return nil
}
