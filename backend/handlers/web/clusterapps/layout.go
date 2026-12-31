package clusterapps

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodebuild"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

// The endpoints of the frame around the pages. They replace those of the package resources, which has the other types.
var (
	LayoutStatus = byType(resources.LayoutStatus, framed(func(p *page) (*webauth.Response, error) {
		live, err := p.live()
		if err != nil {
			return nil, err
		}
		return p.JSON(http.StatusOK, live)
	}))
	LayoutStar = byType(resources.ToggleStar, framed(func(p *page) (*webauth.Response, error) {
		starred, err := resources.SwitchStar(p.unit, p.User.ID, class, p.workload.ID)
		if err != nil {
			return nil, err
		}
		return p.JSON(http.StatusOK, inertia.P("starred", starred))
	}))
	LayoutAction = byType(resources.LayoutAction, action)
	// LayoutSection is the poll of a page: its section and the state of the frame.
	LayoutSection = byType(func(*webauth.Context) (*webauth.Response, error) { return nil, webauth.NotFound }, framed(poll))
)

func byType(others, own webauth.Handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		if c.Params["type"] == kind {
			return own(c)
		}
		return others(c)
	}
}

func framed(fn func(*page) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) { return within(c, c.Params["uuid"], fn) }
}

func poll(p *page) (*webauth.Response, error) {
	path := p.Query("path")
	switch {
	case path == "":
		return nil, webauth.Fail("path", "The path field is required.")
	case len(path) > 2048 || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//"):
		return nil, webauth.Fail("path", "The path field format is invalid.")
	}
	address, err := url.Parse(path)
	if err != nil {
		return nil, webauth.Fail("path", "The path field format is invalid.")
	}
	route, params, _ := p.App.Table.Find(http.MethodGet, address.Path)
	if route == nil || !p.owns(params) {
		return nil, webauth.NotFound
	}
	p.route, p.params, p.query = route.Name, params, address.Query()
	shown, ok := p.shown()
	if !ok {
		return nil, webauth.NotFound
	}
	props, err := shown.props(p)
	if err != nil {
		return nil, err
	}
	live, err := p.live()
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("sectionProps", props, "live", live))
}

// changes are the actions of the header next to "deploy".
var changes = map[string]func(context.Context, *apiwrite.Service, int64, *int64) (*workload.Changed, error){
	"stop":             workload.Stop,
	"start":            workload.Start,
	"restart":          workload.Restart,
	"remove-container": workload.RemoveContainer,
}

func action(c *webauth.Context) (*webauth.Response, error) {
	change, known := changes[c.Params["action"]]
	deploys := c.Params["action"] == "deploy"
	if !known && !deploys {
		return nil, webauth.NotFound
	}
	var loaded *page
	var acting *apiwrite.Service
	err := c.Write(func(u *apiwrite.Unit) error {
		p, err := open(c, u, c.Params["uuid"])
		if err != nil {
			return err
		}
		loaded, acting = p, (&apiwrite.Call{Unit: u}).Acting()
		return p.need(clusternode.Deploy)
	})
	if err != nil {
		return nil, err
	}
	// An action asks the registry or changes each server on its own, so it runs outside the transaction above.
	var deployed *nodebuild.Deployed
	var changed *workload.Changed
	if deploys {
		deployed, err = nodebuild.Deploy(c, acting, clusternode.Link(), loaded.workload, loaded.access, &c.User.ID)
	} else {
		changed, err = change(c, acting, loaded.workload.ID, &c.User.ID)
	}
	var refusal *workload.Refusal
	if err != nil && !errors.As(err, &refusal) {
		return nil, err
	}
	return within(c, c.Params["uuid"], func(p *page) (*webauth.Response, error) {
		live, err := p.live()
		if err != nil {
			return nil, err
		}
		data := inertia.P("live", live)
		var toasts []resources.Toast
		switch {
		case refusal != nil:
			toasts = append(toasts, resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(refusal.Message)})
		case !deploys:
			if len(changed.Operations) > 0 {
				label := p.kindLabel()
				done := resources.Toast{Type: "success", Title: "Success", Text: "Restart command queued."}
				switch c.Params["action"] {
				case "stop":
					done = resources.Toast{Type: "info", Title: "Info", Text: fmt.Sprintf("Gracefully stopping %s.<br/>It could take a while depending on the %s.", label, label)}
				case "start":
					done = resources.Toast{Type: "success", Title: "Success", Text: "Start command queued."}
				case "remove-container":
					done = resources.Toast{Type: "info", Title: "Info", Text: fmt.Sprintf("Removing the %s container.", label)}
				}
				toasts = append(toasts, done)
			}
			for _, failure := range changed.Failures {
				toasts = append(toasts, resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(failure)})
			}
		case deployed.Build != nil:
			data = data.With("redirect", p.link(buildRoute, "build_uuid", deployed.Build.UUID))
		case deployed.Created:
			data = data.With("redirect", p.link(deploymentRoute, "deployment_uuid", deployed.Operation.UUID))
		case deployed.Queued:
			toasts = append(toasts, resources.Toast{Type: "info", Title: "Info", Text: "Deployment queued. It starts after the running operation."})
		default:
			toasts = append(toasts, resources.Toast{Type: "info", Title: "Info", Text: "This " + p.kindLabel() + " already has an active operation."})
		}
		return resources.Toasts(c, data, toasts...)
	})
}

func (p *page) layout(update, deploy bool) (inertia.Props, error) {
	live, err := p.live()
	if err != nil {
		return nil, err
	}
	menu, search := p.menu()
	at := []string{"type", kind, "uuid", p.workload.UUID}
	menuLabel, starredMenu, hasGit := "Cluster application sections", kind, nodebuild.UsesGit(p.workload.SourceType)
	if p.isDatabase() {
		menuLabel, starredMenu, hasGit = "Cluster database sections", "cluster-database", false
	}
	return inertia.P("type", kind, "uuid", p.workload.UUID, "name", p.workload.Name, "kind", p.kindLabel(), "inStack", false, "hasGitSource", hasGit,
		"menu", inertia.P("label", menuLabel, "starredMenu", starredMenu, "backToStack", nil, "groups", menu),
		"stackMenu", nil, "searchItems", search, "canDeploy", deploy, "canUpdate", update, "live", live, "move", nil,
		"urls", inertia.P("status", p.Path("resource.layout.status", at...), "section", p.Path("resource.layout.section", at...),
			"star", p.Path("resource.layout.star", at...), "action", p.Path("resource.layout.action", append(at, "action", "__action__")...))), nil
}

// menu has only the pages that exist here.
func (p *page) menu() (groups, search []inertia.Props) {
	if p.isDatabase() {
		return p.databaseMenu()
	}
	card := func(id, label string) inertia.Props {
		return inertia.P("id", "cluster-application-"+id, "label", label)
	}
	add := func(label, breadcrumb, href string) {
		search = append(search, inertia.P("label", label, "breadcrumb", breadcrumb, "search_text", label+" "+breadcrumb, "href", p.URL(href), "navigate", true))
	}
	item := func(group, route, label, icon string, active bool, cards ...inertia.Props) inertia.Props {
		href := p.link(route)
		add(label, group, href)
		for _, card := range cards {
			add(card.Get("label").(string), group+" · "+label, href+"#"+card.Get("id").(string))
		}
		return inertia.P("key", route, "label", label, "icon", icon, "href", href, "active", active, "experimental", false,
			"sections", append([]inertia.Props{}, cards...), "showSections", route != showRoute)
	}
	const settings, observe = "Settings", "Observe & troubleshoot"
	first := []inertia.Props{
		item(settings, showRoute, "General", "settings", p.route == showRoute,
			card("details", "Application details"), card("access", "Access"), card("build", "Build & deploy"), card("container", "Container")),
	}
	if nodebuild.UsesGit(p.workload.SourceType) {
		first = append(first, item(settings, gitRoute, "Git Source", "sources", p.route == gitRoute))
	}
	first = append(first,
		item(settings, domainsRoute, "Domains", "globe", p.route == domainsRoute),
		item(settings, portsRoute, "Published Ports", "network", p.route == portsRoute),
		item(settings, envRoute, "Environment Variables", "variables", p.route == envRoute),
		item(settings, storageRoute, "Persistent Storage", "storages", p.route == storageRoute))
	if nodebuild.UsesGit(p.workload.SourceType) {
		first = append(first, item(settings, advancedRoute, "Advanced", "grid", p.route == advancedRoute, card("advanced-build-section", "Build & deploy")))
	}
	first = append(first, item(settings, healthRoute, "Healthcheck", "feedback", p.route == healthRoute))
	const automation = "Automation"
	groups = []inertia.Props{
		inertia.P("group", settings, "items", first),
		inertia.P("group", observe, "items", []inertia.Props{
			item(observe, logsRoute, "Runtime Logs", "unordered-list", p.route == logsRoute),
			item(observe, deploymentsRoute, "Deployment Logs", "time-back", p.route == deploymentsRoute || p.route == deploymentRoute || p.route == buildRoute),
		}),
		inertia.P("group", automation, "items", []inertia.Props{
			item(automation, webhooksRoute, "Webhooks", "webhook", p.route == webhooksRoute),
			item(automation, backupsRoute, "Backups", "database", p.route == backupsRoute || p.route == backupRoute),
		}),
		inertia.P("group", "Operations", "items", []inertia.Props{
			item("Operations", limitsRoute, "Resource Limits", "cpu", p.route == limitsRoute,
				card("cpu-limits", "CPU"), card("memory-limits", "Memory")),
		}),
		inertia.P("group", "Danger Zone", "items", []inertia.Props{
			item("Danger Zone", dangerRoute, "Danger Zone", "danger", p.route == dangerRoute),
		}),
	}
	return groups, search
}

// databaseMenu is the menu of a cluster database.
func (p *page) databaseMenu() (groups, search []inertia.Props) {
	add := func(label, breadcrumb, href string) {
		search = append(search, inertia.P("label", label, "breadcrumb", breadcrumb, "search_text", label+" "+breadcrumb, "href", p.URL(href), "navigate", true))
	}
	card := func(id, label string) inertia.Props { return inertia.P("id", id, "label", label) }
	item := func(group, route, label, icon string, active bool, cards ...inertia.Props) inertia.Props {
		href := p.link(route)
		add(label, group, href)
		for _, card := range cards {
			add(card.Get("label").(string), group+" · "+label, href+"#"+card.Get("id").(string))
		}
		return inertia.P("key", route, "label", label, "icon", icon, "href", href, "active", active, "experimental", false,
			"sections", append([]inertia.Props{}, cards...), "showSections", route != showRoute)
	}
	const settings, observe = "Settings", "Observe & troubleshoot"
	groups = []inertia.Props{
		inertia.P("group", settings, "items", []inertia.Props{
			item(settings, showRoute, "General", "settings", p.route == showRoute,
				card("database-details-section", "Database details"), card("access-section", "Access")),
			item(settings, portsRoute, "Published Ports", "network", p.route == portsRoute),
			item(settings, envRoute, "Environment Variables", "variables", p.route == envRoute),
			item(settings, storageRoute, "Persistent Storage", "storages", p.route == storageRoute),
			item(settings, healthRoute, "Healthcheck", "feedback", p.route == healthRoute),
		}),
		inertia.P("group", observe, "items", []inertia.Props{
			item(observe, logsRoute, "Runtime Logs", "unordered-list", p.route == logsRoute),
			item(observe, deploymentsRoute, "Deployment Logs", "time-back", p.route == deploymentsRoute || p.route == deploymentRoute || p.route == buildRoute),
		}),
		inertia.P("group", "Automation", "items", []inertia.Props{
			item("Automation", webhooksRoute, "Webhooks", "webhook", p.route == webhooksRoute),
			item("Automation", backupsRoute, "Backups", "database", p.route == backupsRoute || p.route == backupRoute),
		}),
		inertia.P("group", "Operations", "items", []inertia.Props{
			item("Operations", limitsRoute, "Resource Limits", "cpu", p.route == limitsRoute,
				card("cluster-application-cpu-limits", "CPU"), card("cluster-application-memory-limits", "Memory")),
		}),
		inertia.P("group", "Danger Zone", "items", []inertia.Props{
			item("Danger Zone", dangerRoute, "Danger Zone", "danger", p.route == dangerRoute),
		}),
	}
	return groups, search
}

// live is the state of the frame that changes without a page load. The page asks for it again every 10 seconds.
func (p *page) live() (inertia.Props, error) {
	status, err := workload.Status(p.unit, p.workload)
	if err != nil {
		return nil, err
	}
	starred, err := resources.Starred(p.unit, p.User.ID, class, p.workload.ID)
	if err != nil {
		return nil, err
	}
	present, err := models.Exists[models.NodeContainer](p.unit.Ctx, "node_workload_id=$1 AND is_managed", p.workload.ID)
	if err != nil {
		return nil, err
	}
	active, err := models.First[models.NodeOperation](p.unit.Ctx, "id DESC",
		"node_workload_id=$1 AND command_type='workload.deploy.v1' AND status IN ('queued','dispatched','running','verifying')", p.workload.ID)
	if err != nil {
		return nil, err
	}
	var deploying any
	if active != nil {
		deploying = p.link(deploymentRoute, "deployment_uuid", active.UUID)
	} else if build, err := models.First[models.NodeBuild](p.unit.Ctx, "id DESC", "node_workload_id=$1 AND status IN ('queued','running')", p.workload.ID); err != nil {
		return nil, err
	} else if build != nil {
		deploying = p.link(buildRoute, "build_uuid", build.UUID)
	}
	pending, hash, err := workload.Pending(p.unit, p.workload)
	if err != nil {
		return nil, err
	}
	mesh := inertia.P("badge", "Internal mesh", "muted", true, "text", "Pending", "href", nil, "external", true, "service", nil)
	if host := p.hostname(); host != "" {
		mesh = inertia.P("badge", "Internal mesh", "muted", false, "text", host, "href", "http://"+host, "external", true, "service", nil)
	}
	return inertia.P(
		"status", status,
		"isRunning", strings.HasPrefix(status, "running"), "containerPresent", present,
		"barStatus", status, "starred", starred, "deployingUrl", deploying, "links", []inertia.Props{mesh},
		"checker", inertia.P("missingVariables", []string{}, "show", pending && p.workload.DesiredState == "running", "hash", phpvalue.OrNil(hash), "diff", []any{}, "canRestart", false),
		"callouts", inertia.P("socketServers", nil, "architecture", nil, "preview", nil)), nil
}

func (p *page) hostname() string {
	if name := phpvalue.OrEmpty(p.workload.InternalDNSName); name != "" {
		return name + workload.DNSSuffix
	}
	return ""
}
