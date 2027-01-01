package clusterapps

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodenetwork"
	"app/internal/nodestack"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

const (
	stackKind = "cluster-stack"

	stackShowRoute        = "project.cluster-stack.show"
	stackDomainsRoute     = "project.cluster-stack.domains"
	stackEnvRoute         = "project.cluster-stack.environment-variables"
	stackStoragesRoute    = "project.cluster-stack.storages"
	stackLogsRoute        = "project.cluster-stack.logs"
	stackDeploymentsRoute = "project.cluster-stack.deployments"
	stackWebhooksRoute    = "project.cluster-stack.webhooks"
	stackBackupsRoute     = "project.cluster-stack.backups"
	stackDangerRoute      = "project.cluster-stack.danger"
	stackTerminalRoute    = "project.cluster-stack.terminal"
)

// stackPage is a request for a stack.
type stackPage struct {
	frame
	stack *models.NodeStack
}

var stackSections = map[string]section[*stackPage]{
	stackShowRoute:               {"General", "ClusterStackGeneral", (*stackPage).general},
	stackDomainsRoute:            {"Domains", "ClusterStackDomains", (*stackPage).domains},
	stackEnvRoute:                {"Environment Variables", "ClusterEnvironmentVariables", (*stackPage).environmentVariables},
	stackStoragesRoute:           {"Persistent Storage", "ClusterStackStorages", (*stackPage).storages},
	stackLogsRoute:               {"Runtime Logs", "ClusterLogs", (*stackPage).logs},
	stackTerminalRoute:           {"Terminal", "ClusterTerminal", (*stackPage).terminal},
	stackDeploymentsRoute:        {"Deployment Logs", "ClusterStackDeployments", (*stackPage).deployments},
	stackWebhooksRoute:           {"Webhooks", "ClusterStackWebhooks", (*stackPage).webhooks},
	stackBackupsRoute:            {"Backups", "ClusterStackBackups", (*stackPage).backups},
	scheduledStackTasksRoute:     {"Scheduled Tasks", "ClusterStackScheduledTasks", (*stackPage).scheduledTasks},
	stackResourceOperationsRoute: {"Resource Operations", "ClusterResourceOperations", (*stackPage).operations},
	tagStackRoute:                {"Tags", "Tags", (*stackPage).tags},
	stackDangerRoute:             {"Danger Zone", "ClusterDanger", (*stackPage).danger},
}

// openStack loads the stack from the teams of the user. It answers 404 for a stack that the user cannot see.
func openStack(c *webauth.Context, u *apiwrite.Unit, uuid string) (*stackPage, error) {
	p := &stackPage{frame: newFrame(c, u)}
	for _, team := range c.User.OpenTeams() {
		stack, err := models.FirstOwned[models.NodeStack](u.Ctx, team.ID, "", "uuid=$2", uuid)
		if err != nil {
			return nil, err
		}
		if stack != nil {
			p.stack = stack
			break
		}
	}
	if p.stack == nil {
		return nil, webauth.Missing("NodeStack")
	}
	if err := p.locate(p.stack.TeamID, p.stack.EnvironmentID, "NodeStack"); err != nil {
		return nil, err
	}
	visible, err := p.may(clusternode.Read)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, webauth.Missing("NodeStack")
	}
	c.ActIn(u, p.stack.TeamID)
	return p, nil
}

func withinStack(c *webauth.Context, uuid string, fn func(*stackPage) (*webauth.Response, error)) (response *webauth.Response, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		p, err := openStack(c, u, uuid)
		if err != nil {
			return err
		}
		response, err = fn(p)
		return err
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

// openedStack runs fn for the stack of a route under project/{project_uuid}.
func openedStack(fn func(*stackPage) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		return withinStack(c, c.Params["stack_uuid"], func(p *stackPage) (*webauth.Response, error) {
			if !p.owns(c.Params) {
				return nil, webauth.Missing("NodeStack")
			}
			return fn(p)
		})
	}
}

func (p *stackPage) owns(params map[string]string) bool {
	return p.contains(params) && params["stack_uuid"] == p.stack.UUID
}

func (p *stackPage) may(level string) (bool, error) {
	return clusternode.AllowsStack(p.unit.Ctx, p.access, level, p.stack.ID)
}

// need answers 403 without the level.
func (p *stackPage) need(level string) error {
	allowed, err := p.may(level)
	if err == nil && !allowed {
		err = webauth.Forbidden
	}
	return err
}

func (p *stackPage) link(route string) string {
	return p.Path(route, p.at("stack_uuid", p.stack.UUID)...)
}

// service is the page of a service of the stack.
func (p *stackPage) service(w *models.NodeWorkload) *page {
	return &page{frame: p.frame, workload: w, stack: p.stack}
}

// ownStack is the page of the stack of a service.
func (p *page) ownStack() *stackPage { return &stackPage{frame: p.frame, stack: p.stack} }

// stackAddress is the name of a service in the network of its stack, or nil outside of a stack.
func (p *page) stackAddress() any {
	if p.stack == nil || p.workload.StackService == nil {
		return nil
	}
	return strings.ToLower(*p.workload.StackService) + "." + workload.StackSearchDomain(p.stack.DNSLabel)
}

func (p *stackPage) hasGit() bool { return phpvalue.OrEmpty(p.stack.GitRepository) != "" }

// usesSSH tells whether the Git repository of the stack is an SSH address.
func (p *stackPage) usesSSH() bool {
	repository := phpvalue.OrEmpty(p.stack.GitRepository)
	if strings.Contains(repository, "://") {
		return strings.HasPrefix(strings.ToLower(repository), "ssh://")
	}
	return strings.Contains(repository, "@") && strings.Contains(repository, ":")
}

// ShowStack is the handler of every page of a stack.
var ShowStack = openedStack(func(p *stackPage) (*webauth.Response, error) {
	shown, ok := stackSections[p.route]
	if !ok {
		return nil, webauth.Missing("NodeStack")
	}
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	deploy, err := p.may(clusternode.Deploy)
	if err != nil {
		return nil, err
	}
	name := p.stack.Name
	return p.Render("Resource/Configuration", inertia.P(
		"title", phpvalue.Shorten(name, 10)+" > "+shown.title+" | Coolify",
		"resource", inertia.P("type", stackKind, "uuid", p.stack.UUID, "name", name, "teamId", p.stack.TeamID,
			"routeParameters", inertia.P("project_uuid", p.project.UUID, "environment_uuid", p.environment.UUID, "stack_uuid", p.stack.UUID),
			"canUpdate", update, "canDeploy", deploy),
		"layout", inertia.Lazy(func() (any, error) { return p.layout(update, deploy) }),
		"navContext", []inertia.Props{inertia.P("depth", 0, "label", "Dashboard", "backTitle", "Back to the main menu", "name", name)},
		"breadcrumbs", inertia.Lazy(func() (any, error) { return p.trail(p.stack.TeamID, name, p.stack.UUID) }),
		"section", inertia.P("routeName", p.route, "component", shown.component),
		"sectionProps", inertia.Lazy(func() (any, error) { return shown.props(p) })))
})

func (p *stackPage) layout(update, deploy bool) (inertia.Props, error) {
	live, err := p.live()
	if err != nil {
		return nil, err
	}
	menu, err := p.menu(p.route)
	if err != nil {
		return nil, err
	}
	at := []string{"type", stackKind, "uuid", p.stack.UUID}
	return inertia.P("type", stackKind, "uuid", p.stack.UUID, "name", p.stack.Name, "kind", "stack", "inStack", false, "hasGitSource", p.hasGit(),
		"menu", menu, "stackMenu", nil, "searchItems", nil, "canDeploy", deploy, "canUpdate", update, "live", live, "move", nil,
		"urls", layoutURLs(p.Context, at)), nil
}

func layoutURLs(c *webauth.Context, at []string) inertia.Props {
	return inertia.P("status", c.Path("resource.layout.status", at...), "section", c.Path("resource.layout.section", at...),
		"star", c.Path("resource.layout.star", at...), "action", c.Path("resource.layout.action", append(at, "action", "__action__")...))
}

// menu has only the pages that exist here. No page is active in the copy on the pages of a service.
func (p *stackPage) menu(active string) (inertia.Props, error) {
	deletes, err := p.may(clusternode.Delete)
	if err != nil {
		return nil, err
	}
	item := func(route, label, icon string) inertia.Props {
		return inertia.P("key", route, "label", label, "icon", icon, "href", p.link(route), "active", route == active, "experimental", false,
			"sections", []inertia.Props{}, "showSections", route != stackShowRoute)
	}
	observe := []inertia.Props{
		item(stackLogsRoute, "Runtime Logs", "unordered-list"),
		item(stackDeploymentsRoute, "Deployment Logs", "time-back"),
	}
	if p.Team != nil && p.Team.Admin() {
		observe = append(observe, item(stackTerminalRoute, "Terminal", "browser-terminal"))
	}
	groups := []inertia.Props{
		inertia.P("group", "Settings", "items", []inertia.Props{
			item(stackShowRoute, "General", "settings"),
			item(stackDomainsRoute, "Domains", "globe"),
			item(stackEnvRoute, "Environment Variables", "variables"),
			item(stackStoragesRoute, "Persistent Storage", "storages"),
		}),
		inertia.P("group", "Observe & troubleshoot", "items", observe),
		inertia.P("group", "Automation", "items", []inertia.Props{
			item(scheduledStackTasksRoute, "Scheduled Tasks", "calendar"),
			item(stackWebhooksRoute, "Webhooks", "webhook"),
			item(stackBackupsRoute, "Backups", "database"),
		}),
		inertia.P("group", "Operations", "items", []inertia.Props{item(stackResourceOperationsRoute, "Resource Operations", "server-update"), item(tagStackRoute, "Tags", "tags")}),
	}
	if deletes {
		groups = append(groups, inertia.P("group", "Danger Zone", "items", []inertia.Props{item(stackDangerRoute, "Danger Zone", "danger")}))
	}
	return inertia.P("label", "Cluster stack sections", "starredMenu", stackKind, "backToStack", nil, "groups", groups), nil
}

func (p *stackPage) status() (string, error) {
	statuses, err := nodestack.Statuses(p.unit, p.stack.ID)
	return statuses[p.stack.ID], err
}

// live is the state of the frame that changes without a page load.
func (p *stackPage) live() (inertia.Props, error) {
	status, err := p.status()
	if err != nil {
		return nil, err
	}
	services, err := nodestack.Services(p.unit.Ctx, p.stack.ID)
	if err != nil {
		return nil, err
	}
	members, err := models.List[models.Node](p.unit.Ctx, "id", "node_cluster_id=$1", p.stack.NodeClusterID)
	if err != nil {
		return nil, err
	}
	links, sockets := []inertia.Props{}, []inertia.Props{}
	for _, w := range services {
		service := p.service(w)
		links = append(links, layoutLink("Stack", service.stackAddress(), nil, false, true, w.StackService))
		links = append(links, service.domainLinks(members, w.StackService)...)
		servers, err := service.socketServers()
		if err != nil {
			return nil, err
		}
		if len(servers) > 0 {
			sockets = append(sockets, inertia.P("service", w.StackService, "server", servers[0]))
		}
	}
	state := phpvalue.OrEmpty(p.stack.DeployStatus)
	deploying := state == nodestack.Queued || state == nodestack.Deploying
	var deployingURL, deployError any
	if deploying {
		deployingURL = p.link(stackDeploymentsRoute)
	}
	if state == nodestack.Failed {
		deployError = phpvalue.OrNil(phpvalue.OrEmpty(p.stack.DeployError))
	}
	return inertia.P("status", status, "isRunning", status != workload.Exited && status != workload.NotDeployed, "containerPresent", false,
		"barStatus", status, "starred", nil, "deployingUrl", deployingURL, "links", links, "checker", nil,
		"callouts", inertia.P("deployError", deployError, "isDeploying", deploying, "socketServices", sockets)), nil
}

func layoutLink(badge string, text, href any, muted, external bool, service *string) inertia.Props {
	return inertia.P("badge", badge, "muted", muted, "text", text, "href", href, "external", external, "service", service)
}

// domainLinks are the public addresses. A domain without a valid certificate opens over HTTP.
func (p *page) domainLinks(members []*models.Node, service *string) []inertia.Props {
	links, certificates := []inertia.Props{}, nodenetwork.Certificates(members)
	for _, route := range nodenetwork.Routes(p.workload) {
		if route.Scheme != "https" || certificates[route.Host].NotAfter <= p.unit.Now().Unix() {
			route.Scheme = "http"
		}
		links = append(links, layoutLink("External", route.URL(), route.URL(), false, true, service))
	}
	return links
}

// socketServers are the servers of a service that controls the containers of its server through a socket.
func (p *page) socketServers() ([]string, error) {
	latest, err := models.First[models.NodeWorkloadRevision](p.unit.Ctx, "id DESC", "node_workload_id=$1", p.workload.ID)
	if err != nil || latest == nil {
		return nil, err
	}
	configuration, err := workload.ReadRevisionConfiguration(p.unit, latest)
	if err != nil {
		return nil, err
	}
	if paths, _ := configuration.Get("container_socket_paths").([]any); len(paths) == 0 {
		return nil, nil
	}
	return models.Pluck[models.Node, string](p.unit.Ctx, "name", "name", "id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1)", p.workload.ID)
}

func framedStack(fn func(*stackPage) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) { return withinStack(c, c.Params["uuid"], fn) }
}

func stackStatus(p *stackPage) (*webauth.Response, error) {
	live, err := p.live()
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, live)
}

func pollStack(p *stackPage) (*webauth.Response, error) {
	if params, err := p.visit(); err != nil {
		return nil, err
	} else if !p.owns(params) {
		return nil, webauth.NotFound
	}
	shown, ok := stackSections[p.route]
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

var stackChanges = map[string]func(context.Context, *apiwrite.Service, int64, *int64) (*workload.Changed, error){
	"stop":    nodestack.Stop,
	"start":   nodestack.Start,
	"restart": nodestack.Restart,
}

// runOnStack does an action of the header for the whole stack. A deployment has no result. It runs outside of a transaction.
func runOnStack(c *webauth.Context, acting *apiwrite.Service, id int64, action string) (*workload.Changed, error) {
	if action != "deploy" {
		return stackChanges[action](c, acting, id, &c.User.ID)
	}
	return nil, acting.InTx(c, func(u *apiwrite.Unit) error {
		_, err := nodestack.Deploy(u, id, &c.User.ID)
		return err
	})
}

func stackAction(c *webauth.Context) (*webauth.Response, error) {
	action := c.Params["action"]
	if action != "deploy" && action != "stop" && action != "restart" {
		return nil, webauth.NotFound
	}
	var id int64
	var acting *apiwrite.Service
	if _, err := withinStack(c, c.Params["uuid"], func(p *stackPage) (*webauth.Response, error) {
		id, acting = p.stack.ID, (&apiwrite.Call{Unit: p.unit}).Acting()
		return nil, p.need(clusternode.Deploy)
	}); err != nil {
		return nil, err
	}
	changed, err := runOnStack(c, acting, id, action)
	refusal, refused := errors.AsType[*workload.Refusal](err)
	if err != nil && !refused {
		return nil, err
	}
	return withinStack(c, c.Params["uuid"], func(p *stackPage) (*webauth.Response, error) {
		live, err := p.live()
		if err != nil {
			return nil, err
		}
		toast := resources.Toast{Type: "success", Title: "Success", Text: "Stack deployment queued. Each service deploys after the services it depends on."}
		if refused {
			toast = resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(refusal.Message)}
		} else if changed != nil {
			reasons := phpvalue.EscapeHTML(strings.Join(changed.Failures, " "))
			if len(changed.Operations) == 0 {
				toast = resources.Toast{Type: "error", Title: "Error", Text: strings.TrimSpace("No service accepted the " + action + ". " + reasons)}
			} else {
				toast.Text = phpvalue.UCFirst(action) + " of " + phpvalue.EscapeHTML(p.stack.Name) + " queued."
				if reasons != "" {
					toast.Text += " Some services refused it: " + reasons
				}
			}
		}
		return resources.Toasts(c, inertia.P("live", live), toast)
	})
}

// serviceAction does an action of the header of a service for its whole stack.
func serviceAction(c *webauth.Context, acting *apiwrite.Service, stack int64) (*webauth.Response, error) {
	action := c.Params["action"]
	changed, err := runOnStack(c, acting, stack, action)
	refusal, refused := errors.AsType[*workload.Refusal](err)
	if err != nil && !refused {
		return nil, err
	}
	return within(c, c.Params["uuid"], func(p *page) (*webauth.Response, error) {
		live, err := p.live()
		if err != nil {
			return nil, err
		}
		data := inertia.P("live", live)
		if refused {
			return resources.Toasts(c, data, resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(refusal.Message)})
		}
		if changed == nil {
			return resources.Toasts(c, data.With("redirect", p.ownStack().link(stackDeploymentsRoute)))
		}
		var toasts []resources.Toast
		title := "No service accepted the " + action + "."
		if len(changed.Operations) > 0 {
			title = "Some services refused the " + action + "."
			toasts = append(toasts, resources.Toast{Type: "success", Title: "Success",
				Text: phpvalue.UCFirst(action) + " of " + phpvalue.EscapeHTML(p.stack.Name) + " queued."})
		}
		if len(changed.Failures) > 0 {
			lines := make([]string, len(changed.Failures))
			for i, failure := range changed.Failures {
				lines[i] = phpvalue.EscapeHTML(failure)
			}
			toasts = append(toasts, resources.Toast{Type: "error", Title: title, Text: strings.Join(lines, "<br>")})
		}
		return resources.Toasts(c, data, toasts...)
	})
}
