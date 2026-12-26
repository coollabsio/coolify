package routes

import (
	"app/handlers/api/applications"
	"app/handlers/api/credentials"
	"app/handlers/api/databases"
	"app/handlers/api/deployments"
	"app/handlers/api/destinations"
	"app/handlers/api/projects"
	"app/handlers/api/servers"
	"app/handlers/api/services"
	"app/handlers/api/variables"
	"app/handlers/web/canvas"
	"app/internal/webauth"
)

func webCanvasRoutes(app *webauth.App) {
	app.Handle("deploy-canvas", canvas.Deploy)
	app.Handle("server.canvas.index", canvas.Servers)
	app.Handle("server.canvas", canvas.Server)

	app.Handle("GET canvas/api/projects/canvas", canvas.Read(canvas.ProjectsGraph))
	app.Handle("GET canvas/api/projects/{uuid}/canvas", canvas.Read(canvas.ProjectGraph))
	app.Handle("GET canvas/api/projects/{uuid}/environments/{environment_name_or_uuid}/canvas", canvas.Read(canvas.EnvironmentGraph))
	app.Handle("PATCH canvas/api/projects/canvas/positions", canvas.Call(canvas.SaveZones("project")))
	app.Handle("PATCH canvas/api/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/positions", canvas.Call(canvas.SaveCards))
	app.Handle("POST canvas/api/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/links", canvas.Call(canvas.CreateLink))
	app.Handle("PATCH canvas/api/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/links/{link_uuid}", canvas.Call(canvas.RenameLink))
	app.Handle("DELETE canvas/api/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/links/{link_uuid}", canvas.Call(canvas.DeleteLink))
	app.Handle("GET canvas/api/servers/canvas", canvas.Read(canvas.ServersGraph))
	app.Handle("GET canvas/api/dashboard/canvas", canvas.Read(canvas.DashboardGraph))
	app.Handle("GET canvas/api/servers/{uuid}/canvas", canvas.Read(canvas.ServerGraph))
	app.Handle("GET canvas/api/servers/{uuid}/canvas/containers", canvas.Read(canvas.ServerContainers))
	app.Handle("GET canvas/api/servers/{uuid}/canvas/usage", canvas.Read(canvas.ServerUsage))
	app.Handle("PATCH canvas/api/servers/canvas/positions", canvas.Call(canvas.SaveZones("server")))
	app.Handle("PATCH canvas/api/dashboard/canvas/positions", canvas.Call(canvas.SaveZones("server")))
	app.Handle("GET canvas/api/tags/canvas", canvas.Read(canvas.TagsGraph))
	app.Handle("POST canvas/api/tags/canvas/links", canvas.Write(canvas.AddTag))
	app.Handle("DELETE canvas/api/tags/canvas/links/{link_id}", canvas.Write(canvas.RemoveTag))
	app.Handle("GET canvas/api/shared-variables/team/canvas", canvas.Read(canvas.VariablesGraph))
	app.Handle("POST canvas/api/shared-variables/team/canvas/links", canvas.Write(canvas.UseVariable))
	app.Handle("DELETE canvas/api/shared-variables/team/canvas/links/{link_id}", canvas.Write(canvas.RemoveVariable))
	app.Handle("GET canvas/api/shared-variables/{scope}/{uuid}/canvas", canvas.Read(canvas.VariablesGraph))
	app.Handle("POST canvas/api/shared-variables/{scope}/{uuid}/canvas/links", canvas.Write(canvas.UseVariable))
	app.Handle("DELETE canvas/api/shared-variables/{scope}/{uuid}/canvas/links/{link_id}", canvas.Write(canvas.RemoveVariable))
}

// webCanvasAPIRoutes are the routes of the REST API that the canvas calls with the browser session: canvas/api/<path> is /api/v1/<path>.
func webCanvasAPIRoutes(app *webauth.App) {
	app.Handle("GET canvas/api/projects", canvas.API(projects.Index))
	app.Handle("POST canvas/api/projects", canvas.API(projects.Create))
	app.Handle("GET canvas/api/projects/{uuid}/environments", canvas.API(projects.Environments))
	app.Handle("POST canvas/api/projects/{uuid}/environments", canvas.API(projects.CreateEnvironment))
	app.Handle("GET canvas/api/servers", canvas.API(servers.Index))
	app.Handle("GET canvas/api/servers/{server_uuid}/destinations", canvas.API(destinations.OfServer))
	app.Handle("GET canvas/api/github-apps", canvas.API(credentials.ListGithub))
	app.Handle("GET canvas/api/security/keys", canvas.API(credentials.ListKeys))
	app.Handle("GET canvas/api/applications/{uuid}", canvas.API(applications.Show))
	app.Handle("GET canvas/api/deployments/{uuid}", canvas.API(deployments.Show))
	app.Handle("GET canvas/api/github-apps/{github_app_id}/repositories", canvas.Call(credentials.Repositories))
	app.Handle("GET canvas/api/github-apps/{github_app_id}/repositories/{owner}/{repo}/branches", canvas.Call(credentials.Branches))
	app.Handle("POST canvas/api/applications/public", canvas.Call(applications.Create(applications.Public)))
	app.Handle("POST canvas/api/applications/private-github-app", canvas.Call(applications.Create(applications.GithubApp)))
	app.Handle("POST canvas/api/applications/private-deploy-key", canvas.Call(applications.Create(applications.DeployKey)))
	app.Handle("POST canvas/api/applications/dockerfile", canvas.Call(applications.Create(applications.Dockerfile)))
	app.Handle("POST canvas/api/applications/dockerimage", canvas.Call(applications.Create(applications.Image)))
	app.Handle("PATCH canvas/api/applications/{uuid}", canvas.Call(applications.Update))
	app.Handle("PATCH canvas/api/applications/{uuid}/envs/bulk", canvas.Call(variables.Bulk("application")))
	app.Handle("POST canvas/api/services", canvas.Call(services.Create))
	app.Handle("PATCH canvas/api/services/{uuid}/envs/bulk", canvas.Call(variables.Bulk("service")))
	app.Handle("POST canvas/api/databases/postgresql", canvas.Call(databases.Create("postgresql")))
	app.Handle("POST canvas/api/databases/mysql", canvas.Call(databases.Create("mysql")))
	app.Handle("POST canvas/api/databases/mariadb", canvas.Call(databases.Create("mariadb")))
	app.Handle("POST canvas/api/databases/mongodb", canvas.Call(databases.Create("mongodb")))
	app.Handle("POST canvas/api/databases/redis", canvas.Call(databases.Create("redis")))
	app.Handle("POST canvas/api/databases/clickhouse", canvas.Call(databases.Create("clickhouse")))
	app.Handle("POST canvas/api/databases/influxdb", canvas.Call(databases.Create("influxdb")))
	app.Handle("POST canvas/api/databases/dragonfly", canvas.Call(databases.Create("dragonfly")))
	app.Handle("POST canvas/api/databases/keydb", canvas.Call(databases.Create("keydb")))
	app.Handle("POST canvas/api/deploy", canvas.Call(deployments.Deploy))
}
