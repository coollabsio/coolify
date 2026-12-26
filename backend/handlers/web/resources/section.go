package resources

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

// Section is one part of the configuration pages: a class in Web\Resource\Sections.
type Section struct {
	// Component is the Svelte component in components/resource/sections.
	Component string
	Props     func(*Page) (inertia.Props, error)
}

// Framed is the handler of a page with the frame of a resource outside the sections. It opens the resource in one transaction.
func Framed(fn func(*Page) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		return write(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
			p, err := Open(c, u)
			if err != nil {
				return nil, err
			}
			return fn(p)
		})
	}
}

// Show is ResourceConfigurationController::show().
func (s Section) Show(c *webauth.Context) (*webauth.Response, error) {
	return write(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
		route := c.Route.Name
		p, err := Open(c, u)
		if err != nil && noDatabase(err) {
			return c.Redirect(c.Path("dashboard")), nil
		}
		if err != nil {
			return nil, err
		}
		if err := p.recordRunningConfiguration(); err != nil {
			return nil, err
		}
		if p.Type == "application" && (!p.hasPage(route) || p.Record.Text("build_pack") == "dockercompose" && route == "project.application.healthcheck") {
			return c.Redirect(p.Link("configuration")), nil
		}
		available, err := p.sectionAvailable(route)
		if err != nil {
			return nil, err
		}
		component := any(nil)
		if available {
			component = s.Component
		}
		resource, err := p.resourceProp()
		if err != nil {
			return nil, err
		}
		name := p.Record.Text("name")
		return c.Render("Resource/Configuration", inertia.P(
			"title", shortened(name)+" > Configuration | Coolify",
			"resource", resource,
			"layout", inertia.Lazy(func() (any, error) { return Layout(p, route) }),
			"navContext", NavContext(p),
			"breadcrumbs", inertia.Lazy(func() (any, error) { return Breadcrumbs(p) }),
			"section", inertia.P("routeName", route, "component", component),
			"sectionProps", inertia.Lazy(func() (any, error) {
				if !available {
					return []any{}, nil
				}
				return s.Props(p)
			})))
	})
}

// NavContext is the prop of the same name: the way back from a resource to the main menu.
func NavContext(p *Page) []inertia.Props {
	return []inertia.Props{inertia.P("depth", 0, "label", "Dashboard", "backTitle", "Back to the main menu", "name", p.Record.Get("name"))}
}

// recordRunningConfiguration gives a running database or service without a configuration hash one.
func (p *Page) recordRunningConfiguration() error {
	if p.Type == "application" || p.Record.Raw("config_hash") != nil {
		return nil
	}
	status, err := p.status()
	if err != nil {
		return err
	}
	if p.Type == "database" && strings.HasPrefix(status, "running") || p.Type == "service" && strings.Contains(status, "running") {
		_, err = p.configurationChanged(true)
	}
	return err
}

func (p *Page) resourceProp() (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	return inertia.P("type", p.Type, "uuid", p.Record.UUID(), "name", p.Record.Text("name"), "teamId", p.TeamID,
		"routeParameters", inertia.P("project_uuid", p.Project.UUID, "environment_uuid", p.Environment.UUID, p.Type+"_uuid", p.Record.UUID()),
		"canUpdate", update, "canDeploy", p.Place.Allows("deploy")), nil
}

func (p *Page) sectionAvailable(route string) (bool, error) {
	switch route {
	case "project.application.swarm":
		host, err := p.Host()
		return err == nil && host != nil && host.Swarm, err
	case "project.application.source":
		return p.gitBased(), nil
	case "project.application.healthcheck":
		return p.Record.Text("build_pack") != "dockercompose", nil
	}
	return true, nil
}

// Pages that an archive site does not have.
var archiveHidden = []string{"project.application.environment-variables", "project.application.persistent-storage", "project.application.backup.",
	"project.application.scheduled-tasks", "project.application.webhooks"}

// hasPage is Application::hasConfigurationPage().
func (p *Page) hasPage(route string) bool {
	return !apiwrite.Bool(p.Record.Raw("is_archive_source")) ||
		!slices.ContainsFunc(archiveHidden, func(prefix string) bool { return strings.HasPrefix(route, prefix) })
}

// shortened is Str::limit($name, 10).
func shortened(name string) string {
	if short := phpvalue.Limit(name, 10); short != name {
		return short + "..."
	}
	return name
}
