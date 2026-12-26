package main

import (
	"net/http"

	"app/handlers/api/applications"
	"app/handlers/api/credentials"
	"app/handlers/api/databases"
	"app/handlers/api/deployments"
	"app/handlers/api/destinations"
	"app/handlers/api/projects"
	"app/handlers/api/servers"
	"app/handlers/api/services"
	"app/handlers/api/variables"
	"app/internal/access"
	"app/internal/api"
	"app/internal/apiwrite"
	"app/internal/webauth"
	"app/routes"
)

// The canvas calls routes of the REST API with the browser session: canvas/api/<path> is /api/v1/<path>.
func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		for route, handler := range canvasReads {
			app.Handle(route, func(c *webauth.Context) (*webauth.Response, error) {
				return c.API(func(w http.ResponseWriter, r *http.Request, p access.Principal) { handler(c.App, w, r, p) }), nil
			})
		}
		for route, handler := range canvasWrites {
			app.Handle(route, func(c *webauth.Context) (*webauth.Response, error) { return c.API(c.App.Write.Handle(handler)), nil })
		}
	})
}

// canvasReads are the routes whose API handler does not use apiwrite.Handler.
var canvasReads = map[string]func(*webauth.App, http.ResponseWriter, *http.Request, access.Principal){
	"GET canvas/api/projects": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		projects.Index(apiContext(a, w, r, p))
	},
	"POST canvas/api/projects": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		projects.Create(apiContext(a, w, r, p))
	},
	"GET canvas/api/projects/{uuid}/environments": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		projects.Environments(apiContext(a, w, r, p))
	},
	"POST canvas/api/projects/{uuid}/environments": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		projects.CreateEnvironment(apiContext(a, w, r, p))
	},
	"GET canvas/api/servers": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		servers.Index(apiContext(a, w, r, p))
	},
	"GET canvas/api/servers/{server_uuid}/destinations": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		destinations.OfServer(apiContext(a, w, r, p))
	},
	"GET canvas/api/github-apps": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		credentials.ListGithub(apiContext(a, w, r, p))
	},
	"GET canvas/api/security/keys": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		credentials.ListKeys(apiContext(a, w, r, p))
	},
	"GET canvas/api/applications/{uuid}": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		applications.Show(&api.Context{App: &api.App{DB: a.DB}, W: w, R: r, P: p})
	},
	"GET canvas/api/deployments/{uuid}": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		deployments.Show(&api.Context{App: &api.App{DB: a.DB}, W: w, R: r, P: p})
	},
}

// apiContext is the context of an API handler for a request with the browser session.
func apiContext(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) *api.Context {
	return &api.Context{App: &api.App{DB: a.DB, Write: a.Write, Effects: a.Write.Effects, Audit: a.Crypt}, W: w, R: r, P: p}
}

var canvasWrites = map[string]apiwrite.Handler{
	"GET canvas/api/github-apps/{github_app_id}/repositories":                         credentials.Repositories,
	"GET canvas/api/github-apps/{github_app_id}/repositories/{owner}/{repo}/branches": credentials.Branches,
	"POST canvas/api/applications/public":                                             applications.Create(applications.Public),
	"POST canvas/api/applications/private-github-app":                                 applications.Create(applications.GithubApp),
	"POST canvas/api/applications/private-deploy-key":                                 applications.Create(applications.DeployKey),
	"POST canvas/api/applications/dockerfile":                                         applications.Create(applications.Dockerfile),
	"POST canvas/api/applications/dockerimage":                                        applications.Create(applications.Image),
	"PATCH canvas/api/applications/{uuid}":                                            applications.Update,
	"PATCH canvas/api/applications/{uuid}/envs/bulk":                                  variables.Bulk("application"),
	"POST canvas/api/services":                                                        services.Create,
	"PATCH canvas/api/services/{uuid}/envs/bulk":                                      variables.Bulk("service"),
	"POST canvas/api/databases/postgresql":                                            databases.Create("postgresql"),
	"POST canvas/api/databases/mysql":                                                 databases.Create("mysql"),
	"POST canvas/api/databases/mariadb":                                               databases.Create("mariadb"),
	"POST canvas/api/databases/mongodb":                                               databases.Create("mongodb"),
	"POST canvas/api/databases/redis":                                                 databases.Create("redis"),
	"POST canvas/api/databases/clickhouse":                                            databases.Create("clickhouse"),
	"POST canvas/api/databases/influxdb":                                              databases.Create("influxdb"),
	"POST canvas/api/databases/dragonfly":                                             databases.Create("dragonfly"),
	"POST canvas/api/databases/keydb":                                                 databases.Create("keydb"),
	"POST canvas/api/deploy":                                                          deployments.Deploy,
}
