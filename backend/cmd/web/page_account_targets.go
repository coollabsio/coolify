package main

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/cloneresource"
	"app/internal/inertia"
	"app/internal/webauth"
)

// forWriters is Gate::authorize('createAnyResource').
func forWriters(handler webauth.Handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		access, err := c.AccessTo(c.Team.ID)
		if err != nil {
			return nil, err
		}
		if !access.Allows("write", "", "", "") {
			return nil, webauth.Forbidden
		}
		return handler(c)
	}
}

// answerTargets sends the choices of one step, or why there are none.
func answerTargets(c *webauth.Context, items []inertia.Props, none string) (*webauth.Response, error) {
	if len(items) == 0 && none != "" {
		return c.JSON(http.StatusOK, inertia.P("error", none))
	}
	return c.JSON(http.StatusOK, inertia.P("items", items))
}

func targetServers(c *webauth.Context) (*webauth.Response, error) {
	items := []inertia.Props{}
	err := c.Write(func(u *apiwrite.Unit) error {
		servers, _, err := usableServers(c, u)
		for _, s := range servers {
			items = append(items, inertia.P("id", s.record.ID(), "name", s.record.Get("name"), "description", s.record.Get("description")))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return answerTargets(c, items, "")
}

// placeableServer is a server of the team where the user can place resources, or nil.
func placeableServer(c *webauth.Context, u *apiwrite.Unit, id int64) (*apiwrite.Record, error) {
	servers, err := u.List("server", "id", "id=$1 AND team_id=$2", id, c.Team.ID)
	if err != nil || len(servers) == 0 {
		return nil, err
	}
	if err := callIn(c, u).Authorize("placeResource", &apiwrite.Resource{Record: servers[0]}); apiwrite.IsDenied(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return servers[0], nil
}

func targetDestinations(c *webauth.Context) (*webauth.Response, error) {
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("server", "required|integer|min:0")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	items, none := []inertia.Props{}, "No destinations found on this server"
	err := c.Write(func(u *apiwrite.Unit) error {
		server, err := placeableServer(c, u, apiwrite.Int(form.Get("server")))
		if err != nil {
			return err
		}
		if server == nil {
			none = "Server not found"
			return nil
		}
		networks, err := serverNetworks(u, server)
		for _, network := range networks {
			name := network.Get("network")
			if name == nil {
				name = "default"
			}
			items = append(items, inertia.P("uuid", network.UUID(), "name", network.Get("name"), "network", name))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return answerTargets(c, items, none)
}

func targetProjects(c *webauth.Context) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	projects, err := teamProjects(c, access, "id")
	if err != nil {
		return nil, err
	}
	items := []inertia.Props{}
	for _, p := range projects {
		items = append(items, inertia.P("uuid", p.uuid, "name", p.name, "description", p.description))
	}
	return answerTargets(c, items, "Please create a project first")
}

func targetEnvironments(c *webauth.Context) (*webauth.Response, error) {
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("project", "required|string|max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	c.Params["project_uuid"] = form.Text("project")
	p, err := findPlace(c, false)
	if missing := (*webauth.Abort)(nil); errors.As(err, &missing) {
		return nil, webauth.NotFound
	}
	if err != nil {
		return nil, err
	}
	environments, err := openEnvironments(c, p)
	if err != nil {
		return nil, err
	}
	items := []inertia.Props{}
	for _, e := range environments {
		items = append(items, inertia.P("uuid", e.uuid, "name", e.name, "description", e.description))
	}
	return answerTargets(c, items, "No environments found in project")
}

// chooseTarget is SearchController::choose(): it creates a database or a service, and opens the form of an application.
func chooseTarget(c *webauth.Context) (*webauth.Response, error) {
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("type", "required|string|max:255"), apiwrite.F("server", "required|integer|min:0"), apiwrite.F("destination", "required|string|max:255"),
		apiwrite.F("project", "required|string|max:255"), apiwrite.F("environment", "required|string|max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	notFound := func() (*webauth.Response, error) {
		return c.JSON(http.StatusNotFound, inertia.P("message", "Server, destination, project, or environment not found."))
	}
	kind := form.Text("type")
	offered, err := creatableItems(c, true)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(offered, func(item inertia.Props) bool { return item.Get("type") == kind && item.Get("resourceType") != nil }) {
		return notFound()
	}
	c.Params["project_uuid"], c.Params["environment_uuid"] = form.Text("project"), form.Text("environment")
	p, err := findPlace(c, false)
	if missing := (*webauth.Abort)(nil); errors.As(err, &missing) {
		return notFound()
	}
	if err != nil {
		return nil, err
	}
	location := ""
	err = c.Write(func(u *apiwrite.Unit) error {
		server, err := placeableServer(c, u, apiwrite.Int(form.Get("server")))
		if err != nil || server == nil {
			return err
		}
		networks, err := serverNetworks(u, server)
		if err != nil {
			return err
		}
		network := slices.IndexFunc(networks, func(n *apiwrite.Record) bool { return n.UUID() == form.Text("destination") })
		if network < 0 {
			return nil
		}
		wanted, _, err := pendingOf(u, kind, "")
		if err != nil {
			return err
		}
		if wanted == nil {
			if strings.HasPrefix(kind, oneClick) {
				return webauth.NotFound
			}
			location = c.Path("project.resource.create", p.params()...) + "?type=" + url.QueryEscape(kind) + "&destination=" + url.QueryEscape(networks[network].UUID()) +
				"&server_id=" + strconv.FormatInt(server.ID(), 10)
			return nil
		}
		settings, err := u.ServerSettings(server.ID())
		if err != nil {
			return err
		}
		if settings == nil || apiwrite.ServerRole(settings) == "build" {
			return &webauth.Abort{Status: http.StatusForbidden}
		}
		location, err = wanted.create(c, u, p, &cloneresource.Destination{Record: networks[network], Server: server}, "")
		return err
	})
	if err != nil {
		return nil, err
	}
	if location == "" {
		return notFound()
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", location))
}
