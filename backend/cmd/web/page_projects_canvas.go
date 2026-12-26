package main

import (
	"cmp"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("deploy-canvas", deployCanvas)
		app.Handle("tags.canvas", func(c *webauth.Context) (*webauth.Response, error) { return tagsCanvas(c, nil) })
		app.Handle("tags.canvas.store", storeCanvasTag)
		app.Handle("project.canvas.index", projectsCanvas)
		app.Handle("project.canvas.index.store", storeCanvasProject)
		app.Handle("project.canvas", func(c *webauth.Context) (*webauth.Response, error) {
			p, err := findPlace(c, false)
			if err != nil {
				return nil, err
			}
			rememberCanvas(c, "project")
			return projectCanvas(c, p)
		})
		app.Handle("project.canvas.environment.store", storeCanvasEnvironment)
		app.Handle("project.environment.canvas", environmentCanvas)
		app.Handle("server.canvas.index", serversCanvas)
		for _, scope := range variableScopes {
			app.Handle("shared-variables."+scope+".canvas", variablesCanvasPage)
			app.Handle("shared-variables."+scope+".canvas.store", storeCanvasVariable)
		}
	})
}

func rememberCanvas(c *webauth.Context, page string) {
	c.Cookies.Forever(viewCookie(c, page), "canvas")
}

// dataset are the data-* attributes of the canvas. Its API calls send the team, so they keep the team of the page.
func dataset(c *webauth.Context, team int64, attributes ...any) inertia.Props {
	return inertia.P(attributes...).With("team", strconv.FormatInt(team, 10)).With("user", strconv.FormatInt(c.User.ID, 10))
}

// linkIf is the relative URL of a route, or null when the user cannot use it.
func linkIf(c *webauth.Context, allowed bool, route string, params ...string) any {
	if !allowed {
		return nil
	}
	return c.Path(route, params...)
}

// failedCanvas renders the canvas again after a failed form: field errors, or a toast.
func failedCanvas(c *webauth.Context, failure error, fields bool, path string, page func(errors inertia.Props) (*webauth.Response, error)) (*webauth.Response, error) {
	c.RenderAs(path)
	if fields {
		messages, err := tagFailure(c, failure)
		if err != nil {
			return nil, err
		}
		return page(messages)
	}
	text, err := webshell.ErrorText(c, failure)
	if err != nil {
		return nil, err
	}
	webshell.FlashToast(c, webshell.Toast("error", text))
	return page(nil)
}

func withErrors(props, errors inertia.Props) inertia.Props {
	if errors == nil {
		return props
	}
	return props.With("errors", errors)
}

func deployCanvas(c *webauth.Context) (*webauth.Response, error) {
	catalog, err := templates(c)
	if err != nil {
		return nil, err
	}
	creates, err := writesTeam(c)
	if err != nil {
		return nil, err
	}
	names, logos := [][2]string{}, inertia.Props{}
	for _, entry := range catalog {
		names = append(names, [2]string{entry.Key, apiwrite.Headline(entry.Key)})
		if logo, ok := serviceLogo(c, catalog, entry.Key, "").(inertia.Props); ok {
			logos = append(logos, inertia.Prop{Name: entry.Key, Value: []any{logo.Get("src"), logo.Get("fallback")}})
		}
	}
	slices.SortStableFunc(names, func(a, b [2]string) int { return phpvalue.Compare(asciiLower(a[1]), asciiLower(b[1])) })
	files, err := filepath.Glob(filepath.Join(publicDirectory(), "svgs/resources/*.svg"))
	if err != nil {
		return nil, err
	}
	named := inertia.Props{}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".svg")
		named = append(named, inertia.Prop{Name: name, Value: logoURL(c, name)})
	}
	var icons any = named
	if len(named) == 0 {
		icons = []any{}
	}
	add := "0"
	if creates {
		add = "1"
	}
	return c.Render("Canvas/Deploy", inertia.P("title", "Deploy canvas | Coolify", "serviceTemplates", names, "serviceLogos", logos, "resourceLogos", icons,
		"canvas", inertia.P("team", strconv.FormatInt(c.Team.ID, 10), "canAdd", add)))
}

// asciiLower is strtolower().
func asciiLower(text string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, text)
}

// writesTeam is createAnyResource without an environment.
func writesTeam(c *webauth.Context) (bool, error) {
	access, err := c.AccessTo(c.Team.ID)
	return err == nil && access.Allows("write", "", "", ""), err
}

func tagsCanvas(c *webauth.Context, errors inertia.Props) (*webauth.Response, error) {
	rememberCanvas(c, "tags")
	writes, err := writesTeam(c)
	if err != nil {
		return nil, err
	}
	return c.Render("Canvas/Tags", withErrors(inertia.P("title", "Tags > Canvas | Coolify", "canvas", dataset(c, c.Team.ID, "mode", "tags", "endpoint", "/tags/canvas"),
		"listUrl", c.Path("tags.show"), "canvasUrl", c.Path("tags.canvas"), "storeTagUrl", linkIf(c, writes, "tags.canvas.store")), errors))
}

func storeCanvasTag(c *webauth.Context) (*webauth.Response, error) {
	name, err := newTag(c)
	if err == nil {
		return c.Redirect(c.Path("tags.show", "tagName", name)), nil
	}
	return failedCanvas(c, err, true, c.Path("tags.canvas"), func(errors inertia.Props) (*webauth.Response, error) { return tagsCanvas(c, errors) })
}

const onlyAdminsMove = "Only team admins can move cards and edit links."

func projectsCanvas(c *webauth.Context) (*webauth.Response, error) {
	rememberCanvas(c, "projects")
	writes, err := writesTeam(c)
	if err != nil {
		return nil, err
	}
	return c.Render("Canvas/Projects", inertia.P("title", "Projects > Canvas | Coolify",
		"canvas", dataset(c, c.Team.ID, "endpoint", "/projects/canvas", "empty", "No resources in your projects yet", "viewOnly", onlyAdminsMove),
		"listUrl", c.Path("project.index"), "storeProjectUrl", linkIf(c, writes, "project.canvas.index.store")))
}

func storeCanvasProject(c *webauth.Context) (*webauth.Response, error) {
	path, err := newProject(c)
	if err == nil {
		return c.Redirect(path), nil
	}
	return failedCanvas(c, err, false, c.Path("project.canvas.index"), func(inertia.Props) (*webauth.Response, error) { return projectsCanvas(c) })
}

func projectCanvas(c *webauth.Context, p *place) (*webauth.Response, error) {
	breadcrumbs, err := placeBreadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	updates := p.access.Allows("write", p.project.uuid, "", "")
	return c.Render("Canvas/Project", inertia.P("title", p.project.name+" > Canvas | Coolify",
		"canvas", dataset(c, p.team, "endpoint", "/projects/"+p.project.uuid+"/canvas", "empty", "No resources in this project yet", "viewOnly", onlyAdminsMove),
		"projectName", p.project.name,
		"urls", inertia.P("list", c.Path("project.show", p.params()...), "settings", linkIf(c, updates, "project.edit", p.params()...),
			"storeEnvironment", linkIf(c, updates, "project.canvas.environment.store", p.params()...)),
		"breadcrumbs", breadcrumbs))
}

func storeCanvasEnvironment(c *webauth.Context) (*webauth.Response, error) {
	p, err := findPlace(c, true)
	if err != nil {
		return nil, err
	}
	uuid, err := newEnvironment(c, p)
	if err == nil {
		return c.Redirect(c.Path("project.resource.index", "project_uuid", p.project.uuid, "environment_uuid", uuid)), nil
	}
	return failedCanvas(c, err, false, c.Path("project.canvas", p.params()...), func(inertia.Props) (*webauth.Response, error) { return projectCanvas(c, p) })
}

func environmentCanvas(c *webauth.Context) (*webauth.Response, error) {
	p, err := findPlace(c, false)
	if err != nil {
		return nil, err
	}
	rememberCanvas(c, "environment")
	creates, err := writesTeam(c)
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := placeBreadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	var create any
	if creates {
		create = c.Path("deploy-canvas") + "?project=" + p.project.uuid + "&environment=" + p.environment.uuid
	}
	return c.Render("Canvas/Environment", inertia.P("title", p.environment.name+" > Canvas | Coolify",
		"canvas", dataset(c, p.team, "project", p.project.uuid, "environment", p.environment.uuid, "new", cmp.Or(create, any(""))),
		"environmentName", p.environment.name,
		"urls", inertia.P("list", c.Path("project.resource.index", p.params()...), "canvas", c.Path("project.environment.canvas", p.params()...),
			"sharedVariables", c.Path("shared-variables.environment.show", p.params()...),
			"settings", linkIf(c, p.access.Allows("write", p.project.uuid, "", ""), "project.environment.edit", p.params()...), "newResource", create),
		"breadcrumbs", breadcrumbs))
}

func serversCanvas(c *webauth.Context) (*webauth.Response, error) {
	rememberCanvas(c, "servers")
	writes, err := writesTeam(c)
	if err != nil {
		return nil, err
	}
	return c.Render("Canvas/Servers", inertia.P("title", "Servers > Canvas | Coolify", "serverLayout", nil, "canvas", dataset(c, c.Team.ID, "endpoint", "/servers/canvas"),
		"listUrl", c.Path("server.index"), "newServerUrl", linkIf(c, writes, "server.create")))
}

// canvasOwner is findVariableOwner() with the 404 of the canvas, which looks only for the environment.
func canvasOwner(c *webauth.Context) (*variableOwner, error) {
	o, err := findVariableOwner(c)
	if abort, ok := err.(*webauth.Abort); ok && abort.Status == http.StatusNotFound && c.Params["environment_uuid"] != "" {
		return nil, webauth.Missing("Environment")
	}
	if err == nil && !o.reads() {
		return nil, webauth.Forbidden
	}
	return o, err
}

func variablesCanvasPage(c *webauth.Context) (*webauth.Response, error) {
	o, err := canvasOwner(c)
	if err != nil {
		return nil, err
	}
	rememberCanvas(c, o.scope+"_variables")
	return variablesCanvas(c, o, nil)
}

func variablesCanvas(c *webauth.Context, o *variableOwner, errors inertia.Props) (*webauth.Response, error) {
	endpoint := "/shared-variables/team/canvas"
	if o.scope != "team" {
		endpoint = "/shared-variables/" + o.scope + "/" + o.uuid + "/canvas"
	}
	props := inertia.P("title", apiwrite.Headline(o.scope)+" Variables > Canvas | Coolify", "canvas", dataset(c, c.Team.ID, "mode", "variables", "endpoint", endpoint),
		"listUrl", c.RouteURL(o.page(), o.params()...), "canvasUrl", o.canvas(c), "storeVariableUrl", linkIf(c, o.updates(), "shared-variables."+o.scope+".canvas", o.params()...))
	breadcrumbs, err := o.breadcrumbs(c)
	if err != nil {
		return nil, err
	}
	if breadcrumbs != nil {
		props = props.With("breadcrumbs", breadcrumbs)
	}
	return renderVariables(c, "Canvas/SharedVariables", withErrors(props, errors))
}

func storeCanvasVariable(c *webauth.Context) (*webauth.Response, error) {
	o, err := canvasOwner(c)
	if err != nil {
		return nil, err
	}
	in := variableInput(c.Form())
	in.Set("is_literal", false)
	page := func(errors inertia.Props) (*webauth.Response, error) { return variablesCanvas(c, o, errors) }
	if errs := in.Validate(apiwrite.MessagesOf("environmentVariableKeyMessages()"), variableRules...); errs.Any() {
		return failedCanvas(c, webauth.Errors(errs), true, o.canvas(c), page)
	}
	if err := c.Write(func(u *apiwrite.Unit) error { return createVariable(u, c, o, in) }); err != nil {
		return failedCanvas(c, err, false, o.canvas(c), page)
	}
	return c.Redirect(o.canvas(c)), nil
}
