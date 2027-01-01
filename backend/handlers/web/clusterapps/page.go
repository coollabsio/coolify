// Package clusterapps serves the pages of the applications, databases and stacks that run on a cluster.
package clusterapps

import (
	"context"
	"net/url"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodepreview"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/workload"
	"app/models"
)

const (
	kind  = "cluster-application" // The type of the resource in the routes and the props.
	class = `App\Models\NodeWorkload`

	showRoute        = "project.cluster-application.show"
	deploymentsRoute = "project.cluster-application.deployments"
	deploymentRoute  = "project.cluster-application.deployment.show"
	buildRoute       = "project.cluster-application.build.show"
	logsRoute        = "project.cluster-application.logs"
	dangerRoute      = "project.cluster-application.danger"
	domainsRoute     = "project.cluster-application.domains"
	portsRoute       = "project.cluster-application.ports"
	envRoute         = "project.cluster-application.environment-variables"
	storageRoute     = "project.cluster-application.storage"
	healthRoute      = "project.cluster-application.healthcheck"
	gitRoute         = "project.cluster-application.git-source"
	limitsRoute      = "project.cluster-application.resource-limits"
	advancedRoute    = "project.cluster-application.advanced"
	webhooksRoute    = "project.cluster-application.webhooks"
	backupsRoute     = "project.cluster-application.backups"
	backupRoute      = "project.cluster-application.backup.show"
	importRoute      = "project.cluster-application.database-import."
	previewsRoute    = "project.cluster-application.previews"
	maintenanceRoute = "project.cluster-application.maintenance"
	metricsRoute     = "project.cluster-application.metrics"
	filesRoute       = "project.cluster-application.files"
	terminalRoute    = "project.cluster-application.terminal"
)

// frame is one request for a resource of a cluster, in the transaction that loaded it.
type frame struct {
	*webauth.Context
	unit                 *apiwrite.Unit
	project, environment webplace.Parent
	access               *webauth.Access // In the team of the resource, which can differ from the session team.

	// The page that the user sees. A poll asks for it with the route of the poll.
	route  string
	params map[string]string
	query  url.Values
}

// page is a request for an application, a database or a service of a stack.
type page struct {
	frame
	workload *models.NodeWorkload
	stack    *models.NodeStack // The stack of a service, or nil.

	// after is the part of a storage action that runs without a transaction. It gives the text for the user.
	after func(context.Context) (string, error)
}

func newFrame(c *webauth.Context, u *apiwrite.Unit) frame {
	return frame{Context: c, unit: u, route: c.Route.Name, params: c.Params, query: c.R.URL.Query()}
}

// locate loads the place of a resource and the access of the user in its team. model is the name for a 404.
func (f *frame) locate(team int64, environmentID *int64, model string) error {
	if environmentID == nil {
		return webauth.Missing(model)
	}
	environment, err := models.First[models.Environment](f.unit.Ctx, "", "id=$1", *environmentID)
	if err != nil {
		return err
	}
	if environment == nil {
		return webauth.Missing(model)
	}
	project, err := models.FirstOwned[models.Project](f.unit.Ctx, team, "", "id=$2", environment.ProjectID)
	if err != nil {
		return err
	}
	if project == nil {
		return webauth.Missing(model)
	}
	f.project = webplace.Parent{ID: project.ID, UUID: project.UUID, Name: project.Name}
	f.environment = webplace.Parent{ID: environment.ID, UUID: environment.UUID, Name: environment.Name}
	f.access, err = f.AccessTo(team)
	return err
}

// at gives the parameters of a route below the environment.
func (f *frame) at(more ...string) []string {
	return append([]string{"project_uuid", f.project.UUID, "environment_uuid", f.environment.UUID}, more...)
}

func (f *frame) trail(team int64, name, uuid string) (any, error) {
	return resources.Trail{Team: team, Access: f.access, Project: f.project, Environment: f.environment, Name: name, UUID: uuid}.Props(f.Context, f.unit)
}

func (f *frame) contains(params map[string]string) bool {
	return params["project_uuid"] == f.project.UUID && params["environment_uuid"] == f.environment.UUID
}

// open loads the application from the teams of the user. It answers 404 for an application that the user cannot see.
func open(c *webauth.Context, u *apiwrite.Unit, uuid string) (*page, error) {
	p := &page{frame: newFrame(c, u)}
	for _, team := range c.User.OpenTeams() {
		workload, err := models.FirstOwned[models.NodeWorkload](u.Ctx, team.ID, "", "uuid=$2", uuid)
		if err != nil {
			return nil, err
		}
		if workload != nil {
			p.workload = workload
			break
		}
	}
	if p.workload == nil {
		return nil, webauth.Missing("NodeWorkload")
	}
	team := p.workload.TeamID
	if err := p.locate(team, p.workload.EnvironmentID, "NodeWorkload"); err != nil {
		return nil, err
	}
	if id := p.workload.NodeStackID; id != nil {
		stack, err := models.FirstOwned[models.NodeStack](u.Ctx, team, "", "id=$2", *id)
		if err != nil || stack == nil {
			return nil, orMissing(err)
		}
		p.stack = stack
	}
	if visible, err := p.may(clusternode.Read); err != nil || !visible {
		return nil, orMissing(err)
	}
	c.ActIn(u, team)
	return p, nil
}

func orMissing(err error) error {
	if err != nil {
		return err
	}
	return webauth.Missing("NodeWorkload")
}

// opened runs fn for the application of a route under project/{project_uuid}.
func opened(fn func(*page) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		return within(c, c.Params["workload_uuid"], func(p *page) (*webauth.Response, error) {
			if !p.owns(c.Params) {
				return nil, webauth.Missing("NodeWorkload")
			}
			return fn(p)
		})
	}
}

// within runs fn for an application in one transaction.
func within(c *webauth.Context, uuid string, fn func(*page) (*webauth.Response, error)) (response *webauth.Response, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		p, err := open(c, u, uuid)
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

func (p *page) owns(params map[string]string) bool {
	return p.contains(params) && params["workload_uuid"] == p.workload.UUID
}

func (p *page) may(level string) (bool, error) {
	return clusternode.AllowsWorkload(p.unit.Ctx, p.access, level, p.workload.ID)
}

// need answers 403 without the level.
func (p *page) need(level string) error {
	allowed, err := p.may(level)
	if err == nil && !allowed {
		err = webauth.Forbidden
	}
	return err
}

func (p *page) link(route string, more ...string) string {
	return p.Path(route, p.at(append([]string{"workload_uuid", p.workload.UUID}, more...)...)...)
}

// section is the content of one page.
type section[P any] struct {
	title     string
	component string // In components/resource/sections.
	props     func(P) (inertia.Props, error)
}

var sections = map[string]section[*page]{
	showRoute:        {"General", "ClusterGeneral", (*page).general},
	deploymentsRoute: {"Deployment Logs", "ClusterDeployments", (*page).deployments},
	deploymentRoute:  {"Deployment", "ClusterDeployments", (*page).deployments},
	buildRoute:       {"Deployment", "ClusterDeployments", (*page).deployments},
	logsRoute:        {"Runtime Logs", "ClusterLogs", (*page).logs},
	domainsRoute:     {"Domains", "ClusterDomains", (*page).domains},
	dangerRoute:      {"Danger Zone", "ClusterDanger", (*page).danger},
	portsRoute:       {"Published Ports", "ClusterPorts", (*page).portsView},
	envRoute:         {"Environment Variables", "ClusterEnvironmentVariables", (*page).environmentVariables},
	storageRoute:     {"Persistent Storage", "ClusterStorage", (*page).storage},
	healthRoute:      {"Healthcheck", "HealthCheck", (*page).healthcheck},
	gitRoute:         {"Git Source", "ClusterGitSource", (*page).gitSource},
	limitsRoute:      {"Resource Limits", "ClusterResourceLimits", (*page).resources},
	advancedRoute:    {"Advanced", "ClusterAdvanced", (*page).advanced},
	webhooksRoute:    {"Webhooks", "Webhooks", (*page).webhooks},
	backupsRoute:     {"Backups", "ClusterBackups", (*page).backups},
	backupRoute:      {"Backups", "ClusterBackups", (*page).backups},
	previewsRoute:    {"Previews", "ClusterPreviews", (*page).previews},
	maintenanceRoute: {"Maintenance Mode", "ClusterMaintenance", (*page).maintenance},
	metricsRoute:     {"Metrics", "ClusterMetrics", (*page).metrics},
	filesRoute:       {"Files", "ClusterFiles", (*page).files},
	terminalRoute:    {"Terminal", "ClusterTerminal", (*page).terminal},

	serversRoute:            {"Scaling", "ClusterScaling", (*page).clusterScaling},
	resourceOperationsRoute: {"Resource Operations", "ClusterResourceOperations", (*page).operations},
	scheduledTasksRoute:     {"Scheduled Tasks", "ScheduledTasks", (*page).scheduledTasks},
	tagApplicationRoute:     {"Tags", "Tags", (*page).tags},
}

// shown is the section of the route, with the database General page and the pages that a database does not have.
func (p *page) shown() (section[*page], bool) {
	shown, ok := sections[p.route]
	if !ok {
		return section[*page]{}, false
	}
	switch p.route {
	case previewsRoute, advancedRoute: // A stack has the settings of its services, and an application the ones of its previews.
		ok = nodepreview.CanHavePreviews(p.workload)
	case webhooksRoute: // The events of a pull request go to the application.
		ok = !nodepreview.IsPreview(p.workload)
	case resourceOperationsRoute: // A preview goes with its application, and a service with its stack.
		ok = p.ownOperations()
	case maintenanceRoute: // Maintenance mode is for an application, not a database, preview, or service of a stack (decision 0052).
		ok = workload.SupportsMaintenanceMode(p.workload)
	}
	if !ok {
		return section[*page]{}, false
	}
	if !p.isDatabase() {
		return shown, true
	}
	switch p.route {
	case showRoute:
		shown.component, shown.props = "ClusterDatabaseGeneral", (*page).databaseGeneral
	case serversRoute, domainsRoute, gitRoute, advancedRoute, maintenanceRoute:
		return section[*page]{}, false
	}
	return shown, true
}

// ownOperations tells if the resource is cloned and moved on its own.
func (p *page) ownOperations() bool {
	return !nodepreview.IsPreview(p.workload) && p.workload.NodeStackID == nil
}

// Show is the handler of every page.
var Show = opened(func(p *page) (*webauth.Response, error) {
	shown, ok := p.shown()
	if !ok {
		return nil, webauth.Missing("NodeWorkload")
	}
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	deploy, err := p.may(clusternode.Deploy)
	if err != nil {
		return nil, err
	}
	name := p.workload.Name
	topName, topUUID := name, p.workload.UUID
	if p.stack != nil { // A stack is the resource of the pages of its services too.
		topName, topUUID = p.stack.Name, p.stack.UUID
	}
	navContext := []inertia.Props{inertia.P("depth", 0, "label", "Dashboard", "backTitle", "Back to the main menu", "name", topName)}
	if p.stack != nil {
		navContext = append(navContext, inertia.P("depth", 1, "label", "Stack", "backTitle", "Back to the stack menu", "name", name))
	}
	return p.Render("Resource/Configuration", inertia.P(
		"title", phpvalue.Shorten(name, 10)+" > "+shown.title+" | Coolify",
		"resource", inertia.P("type", kind, "uuid", p.workload.UUID, "name", name, "teamId", p.workload.TeamID,
			"routeParameters", inertia.P("project_uuid", p.project.UUID, "environment_uuid", p.environment.UUID, "workload_uuid", p.workload.UUID),
			"canUpdate", update, "canDeploy", deploy),
		"layout", inertia.Lazy(func() (any, error) { return p.layout(update, deploy) }),
		"navContext", navContext,
		"breadcrumbs", inertia.Lazy(func() (any, error) { return p.trail(p.workload.TeamID, topName, topUUID) }),
		"section", inertia.P("routeName", p.route, "component", shown.component),
		"sectionProps", inertia.Lazy(func() (any, error) { return shown.props(p) })))
})
