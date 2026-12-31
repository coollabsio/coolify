// Package clusterapps serves the pages of an application that runs on a cluster: General, Deployments and Logs.
package clusterapps

import (
	"net/url"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/models"
)

const (
	kind  = "cluster-application" // The type of the resource in the routes and the props.
	class = `App\Models\NodeWorkload`

	workloads = "node_stack_id IS NULL AND preview_of_id IS NULL" // Applications and databases, not stack services or previews.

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
)

// page is one request for an application, in the transaction that loaded it.
type page struct {
	*webauth.Context
	unit                 *apiwrite.Unit
	workload             *models.NodeWorkload
	project, environment webplace.Parent
	access               *webauth.Access // In the team of the application, which can differ from the session team.

	// The page that the user sees. A poll asks for it with the route of the poll.
	route  string
	params map[string]string
	query  url.Values
}

// open loads the application from the teams of the user. It answers 404 for an application that the user cannot see.
func open(c *webauth.Context, u *apiwrite.Unit, uuid string) (*page, error) {
	p := &page{Context: c, unit: u, route: c.Route.Name, params: c.Params, query: c.R.URL.Query()}
	for _, team := range c.User.OpenTeams() {
		workload, err := models.FirstOwned[models.NodeWorkload](u.Ctx, team.ID, "", "uuid=$2 AND "+workloads, uuid)
		if err != nil {
			return nil, err
		}
		if workload != nil {
			p.workload = workload
			break
		}
	}
	if p.workload == nil || p.workload.EnvironmentID == nil {
		return nil, webauth.Missing("NodeWorkload")
	}
	team := p.workload.TeamID
	environment, err := models.First[models.Environment](u.Ctx, "", "id=$1", *p.workload.EnvironmentID)
	if err != nil || environment == nil {
		return nil, orMissing(err)
	}
	project, err := models.FirstOwned[models.Project](u.Ctx, team, "", "id=$2", environment.ProjectID)
	if err != nil || project == nil {
		return nil, orMissing(err)
	}
	p.project = webplace.Parent{ID: project.ID, UUID: project.UUID, Name: project.Name}
	p.environment = webplace.Parent{ID: environment.ID, UUID: environment.UUID, Name: environment.Name}
	if p.access, err = c.AccessTo(team); err != nil {
		return nil, err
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
	return params["project_uuid"] == p.project.UUID && params["environment_uuid"] == p.environment.UUID && params["workload_uuid"] == p.workload.UUID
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
	return p.Path(route, append([]string{"project_uuid", p.project.UUID, "environment_uuid", p.environment.UUID, "workload_uuid", p.workload.UUID}, more...)...)
}

// section is the content of one page.
type section struct {
	title     string
	component string // In components/resource/sections.
	props     func(*page) (inertia.Props, error)
}

var sections = map[string]section{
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
}

// shown is the section of the route, with the database General page and the pages that a database does not have.
func (p *page) shown() (section, bool) {
	shown, ok := sections[p.route]
	if !ok {
		return section{}, false
	}
	if !p.isDatabase() {
		return shown, true
	}
	switch p.route {
	case showRoute:
		shown.component, shown.props = "ClusterDatabaseGeneral", (*page).databaseGeneral
	case domainsRoute, gitRoute, advancedRoute:
		return section{}, false
	}
	return shown, true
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
	return p.Render("Resource/Configuration", inertia.P(
		"title", phpvalue.Shorten(name, 10)+" > "+shown.title+" | Coolify",
		"resource", inertia.P("type", kind, "uuid", p.workload.UUID, "name", name, "teamId", p.workload.TeamID,
			"routeParameters", inertia.P("project_uuid", p.project.UUID, "environment_uuid", p.environment.UUID, "workload_uuid", p.workload.UUID),
			"canUpdate", update, "canDeploy", deploy),
		"layout", inertia.Lazy(func() (any, error) { return p.layout(update, deploy) }),
		"navContext", []inertia.Props{inertia.P("depth", 0, "label", "Dashboard", "backTitle", "Back to the main menu", "name", name)},
		"breadcrumbs", inertia.Lazy(func() (any, error) {
			return resources.Trail{Team: p.workload.TeamID, Access: p.access, Project: p.project, Environment: p.environment, Name: name, UUID: p.workload.UUID}.Props(p.Context, p.unit)
		}),
		"section", inertia.P("routeName", p.route, "component", shown.component),
		"sectionProps", inertia.Lazy(func() (any, error) { return shown.props(p) })))
})
