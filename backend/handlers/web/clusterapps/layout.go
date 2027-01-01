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
	"app/internal/nodepreview"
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
	}), framedStack(stackStatus))
	LayoutStar = byType(resources.ToggleStar, framed(func(p *page) (*webauth.Response, error) {
		starred, err := resources.SwitchStar(p.unit, p.User.ID, class, p.workload.ID)
		if err != nil {
			return nil, err
		}
		return p.JSON(http.StatusOK, inertia.P("starred", starred))
	}), notServed)
	LayoutAction = byType(resources.LayoutAction, action, stackAction)
	// LayoutSection is the poll of a page: its section and the state of the frame.
	LayoutSection = byType(notServed, framed(poll), framedStack(pollStack))
)

func notServed(*webauth.Context) (*webauth.Response, error) { return nil, webauth.NotFound }

func byType(others, own, stack webauth.Handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		switch c.Params["type"] {
		case kind:
			return own(c)
		case stackKind:
			return stack(c)
		}
		return others(c)
	}
}

func framed(fn func(*page) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) { return within(c, c.Params["uuid"], fn) }
}

// visit makes the page in the query of a poll the one that the user sees. The caller checks its parameters.
func (p *frame) visit() (map[string]string, error) {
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
	if route == nil {
		return nil, webauth.NotFound
	}
	p.route, p.params, p.query = route.Name, params, address.Query()
	return params, nil
}

func poll(p *page) (*webauth.Response, error) {
	if params, err := p.visit(); err != nil {
		return nil, err
	} else if !p.owns(params) {
		return nil, webauth.NotFound
	}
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
	switch c.Params["action"] {
	case "move-options":
		return within(c, c.Params["uuid"], moveOptions)
	case "move":
		return moveToServer(c)
	}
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
	if loaded.stack != nil && c.Params["action"] != "remove-container" {
		return serviceAction(c, acting, loaded.stack.ID)
	}
	// An action asks the registry or changes each server on its own, so it runs outside the transaction above.
	var deployed *nodebuild.Deployed
	var changed *workload.Changed
	if deploys {
		deployed, err = nodebuild.Deploy(c, acting, clusternode.Link(), loaded.workload, &c.User.ID)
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
	var backToStack, stackMenu any
	if p.stack != nil {
		stack := p.ownStack()
		backToStack = stack.link(stackShowRoute)
		if stackMenu, err = stack.menu(""); err != nil {
			return nil, err
		}
	}
	var move any
	if update && deploy {
		if move, err = p.serverMove("", ""); err != nil {
			return nil, err
		}
	}
	return inertia.P("type", kind, "uuid", p.workload.UUID, "name", p.workload.Name, "kind", p.kindLabel(), "inStack", p.stack != nil, "hasGitSource", hasGit,
		"menu", inertia.P("label", menuLabel, "starredMenu", starredMenu, "backToStack", backToStack, "groups", menu),
		"stackMenu", stackMenu, "searchItems", search, "canDeploy", deploy, "canUpdate", update, "live", live, "move", move,
		"urls", layoutURLs(p.Context, at)), nil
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
	first = append(first,
		item(settings, serversRoute, "Scaling", "layers", p.route == serversRoute),
		item(settings, domainsRoute, "Domains", "globe", p.route == domainsRoute),
		item(settings, portsRoute, "Published Ports", "network", p.route == portsRoute),
		item(settings, envRoute, "Environment Variables", "variables", p.route == envRoute),
		item(settings, storageRoute, "Persistent Storage", "storages", p.route == storageRoute))
	if nodepreview.CanHavePreviews(p.workload) {
		first = append(first, item(settings, advancedRoute, "Advanced", "grid", p.route == advancedRoute, card("advanced-build-section", "Build & deploy")))
	}
	first = append(first, item(settings, healthRoute, "Healthcheck", "feedback", p.route == healthRoute))
	observeItems := []inertia.Props{
		item(observe, logsRoute, "Runtime Logs", "unordered-list", p.route == logsRoute),
		item(observe, deploymentsRoute, "Deployment Logs", "time-back", p.route == deploymentsRoute || p.route == deploymentRoute || p.route == buildRoute),
	}
	if p.Team != nil && p.Team.Admin() {
		observeItems = append(observeItems, item(observe, terminalRoute, "Terminal", "browser-terminal", p.route == terminalRoute),
			item(observe, filesRoute, "Files", "folder", p.route == filesRoute).With("experimental", true))
	}
	observeItems = append(observeItems, item(observe, metricsRoute, "Metrics", "graph", p.route == metricsRoute))
	groups = []inertia.Props{
		inertia.P("group", settings, "items", first),
		inertia.P("group", observe, "items", observeItems),
	}
	if nodebuild.UsesGit(p.workload.SourceType) {
		source := []inertia.Props{item("Deploy", gitRoute, "Git Source", "sources", p.route == gitRoute)}
		if nodepreview.CanHavePreviews(p.workload) {
			source = append(source, item("Deploy", previewsRoute, "Previews", "eye", p.route == previewsRoute))
		}
		groups = append(groups, inertia.P("group", "Deploy", "items", source))
	}
	const automation = "Automation"
	automated := []inertia.Props{item(automation, scheduledTasksRoute, "Scheduled Tasks", "calendar", p.route == scheduledTasksRoute)}
	if !nodepreview.IsPreview(p.workload) {
		automated = append(automated, item(automation, webhooksRoute, "Webhooks", "webhook", p.route == webhooksRoute))
	}
	automated = append(automated, item(automation, backupsRoute, "Backups", "database", p.route == backupsRoute || p.route == backupRoute))
	operations := []inertia.Props{}
	if p.ownOperations() {
		operations = append(operations, item("Operations", resourceOperationsRoute, "Resource Operations", "server-update", p.route == resourceOperationsRoute))
	}
	if workload.SupportsMaintenanceMode(p.workload) {
		operations = append(operations, item("Operations", maintenanceRoute, "Maintenance Mode", "bandage", p.route == maintenanceRoute))
	}
	operations = append(operations,
		item("Operations", limitsRoute, "Resource Limits", "cpu", p.route == limitsRoute,
			card("cpu-limits", "CPU"), card("memory-limits", "Memory")),
		item("Operations", tagApplicationRoute, "Tags", "tags", p.route == tagApplicationRoute))
	groups = append(groups,
		inertia.P("group", automation, "items", automated),
		inertia.P("group", "Operations", "items", operations),
		inertia.P("group", "Danger Zone", "items", []inertia.Props{
			item("Danger Zone", dangerRoute, "Danger Zone", "danger", p.route == dangerRoute),
		}),
	)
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
	databaseObserve := []inertia.Props{
		item(observe, logsRoute, "Runtime Logs", "unordered-list", p.route == logsRoute),
		item(observe, deploymentsRoute, "Deployment Logs", "time-back", p.route == deploymentsRoute || p.route == deploymentRoute || p.route == buildRoute),
	}
	if p.Team != nil && p.Team.Admin() {
		databaseObserve = append(databaseObserve, item(observe, terminalRoute, "Terminal", "browser-terminal", p.route == terminalRoute),
			item(observe, filesRoute, "Files", "folder", p.route == filesRoute).With("experimental", true))
	}
	databaseObserve = append(databaseObserve, item(observe, metricsRoute, "Metrics", "graph", p.route == metricsRoute))
	groups = []inertia.Props{
		inertia.P("group", settings, "items", []inertia.Props{
			item(settings, showRoute, "General", "settings", p.route == showRoute,
				card("database-details-section", "Database details"), card("access-section", "Access")),
			item(settings, portsRoute, "Published Ports", "network", p.route == portsRoute),
			item(settings, envRoute, "Environment Variables", "variables", p.route == envRoute),
			item(settings, storageRoute, "Persistent Storage", "storages", p.route == storageRoute),
			item(settings, healthRoute, "Healthcheck", "feedback", p.route == healthRoute),
		}),
		inertia.P("group", observe, "items", databaseObserve),
		inertia.P("group", "Automation", "items", []inertia.Props{
			item("Automation", scheduledTasksRoute, "Scheduled Tasks", "calendar", p.route == scheduledTasksRoute),
			item("Automation", webhooksRoute, "Webhooks", "webhook", p.route == webhooksRoute),
			item("Automation", backupsRoute, "Backups", "database", p.route == backupsRoute || p.route == backupRoute),
		}),
		inertia.P("group", "Operations", "items", []inertia.Props{
			item("Operations", resourceOperationsRoute, "Resource Operations", "server-update", p.route == resourceOperationsRoute),
			item("Operations", limitsRoute, "Resource Limits", "cpu", p.route == limitsRoute,
				card("cluster-application-cpu-limits", "CPU"), card("cluster-application-memory-limits", "Memory")),
			item("Operations", tagApplicationRoute, "Tags", "tags", p.route == tagApplicationRoute),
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
	barStatus, starred, sockets := status, any(nil), any(nil)
	if p.stack == nil {
		if starred, err = resources.Starred(p.unit, p.User.ID, class, p.workload.ID); err != nil {
			return nil, err
		}
	} else { // The top bar shows the stack, which has no star.
		if barStatus, err = p.ownStack().status(); err != nil {
			return nil, err
		}
		servers, err := p.socketServers()
		if err != nil {
			return nil, err
		}
		if len(servers) > 0 {
			sockets = servers
		}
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
	links := []inertia.Props{}
	if p.stack != nil {
		links = append(links, layoutLink("Stack", "Open "+p.stack.Name, p.ownStack().link(stackShowRoute), true, false, nil))
	}
	if host := p.hostname(); host != "" {
		links = append(links, layoutLink("Internal mesh", host, "http://"+host, false, true, nil))
	} else {
		links = append(links, layoutLink("Internal mesh", "Pending", nil, true, true, nil))
	}
	if address := p.stackAddress(); address != nil {
		links = append(links, layoutLink("Stack", address, nil, false, true, nil))
	}
	_, members, err := p.cluster()
	if err != nil {
		return nil, err
	}
	links = append(links, p.domainLinks(members, nil)...)
	preview, err := p.previewCallout()
	if err != nil {
		return nil, err
	}
	return inertia.P(
		"status", status,
		"isRunning", strings.HasPrefix(status, "running"), "containerPresent", present,
		"barStatus", barStatus, "starred", starred, "deployingUrl", deploying, "links", links,
		"checker", inertia.P("missingVariables", []string{}, "show", pending && p.workload.DesiredState == "running", "hash", phpvalue.OrNil(hash), "diff", []any{}, "canRestart", false),
		"callouts", inertia.P("socketServers", sockets, "architecture", nil, "preview", preview)), nil
}

// previewCallout links a preview to its pull request and its application.
func (p *page) previewCallout() (any, error) {
	if p.workload.PreviewOfID == nil {
		return nil, nil
	}
	parent, err := models.FirstOwned[models.NodeWorkload](p.unit.Ctx, p.workload.TeamID, "", "id=$2", *p.workload.PreviewOfID)
	if err != nil || parent == nil {
		return nil, err
	}
	return inertia.P("number", p.workload.PullRequestID, "url", p.workload.PullRequestURL, "parentName", parent.Name,
		"parentHref", p.Path(previewsRoute, p.at("workload_uuid", parent.UUID)...)), nil
}

func (p *page) hostname() string {
	if name := phpvalue.OrEmpty(p.workload.InternalDNSName); name != "" {
		return name + workload.DNSSuffix
	}
	return ""
}
