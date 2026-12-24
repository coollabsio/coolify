package main

import (
	"net/http"

	"app/internal/access"
	"app/internal/apiapps"
	"app/internal/apideploys"
	"app/internal/apidestinations"
	"app/internal/apikeys"
	"app/internal/apiproviders"
	"app/internal/apiservers"
	"app/internal/apiwrite"
	"app/internal/apiwriteapps"
	"app/internal/apiwritecreds"
	"app/internal/apiwritedatabases"
	"app/internal/apiwriteenvs"
	"app/internal/apiwritelife"
	"app/internal/apiwriteservices"
	"app/internal/projects"
	"app/internal/webauth"
)

// The canvas calls routes of the REST API with the browser session: canvas/api/<path> is /api/v1/<path>.
func init() {
	pages = append(pages, func(app *webauth.App) {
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
		projects.Serve(w, r, a.DB, p, "")
	},
	"POST canvas/api/projects": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		projectWriter(a).Project(w, r, p)
	},
	"GET canvas/api/projects/{uuid}/environments": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		projects.Environments(w, r, a.DB, p, r.PathValue("uuid"))
	},
	"POST canvas/api/projects/{uuid}/environments": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		projectWriter(a).Environment(w, r, p)
	},
	"GET canvas/api/servers": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		apiservers.Serve(w, r, a.DB, p, a.Write.Effects, false)
	},
	"GET canvas/api/servers/{server_uuid}/destinations": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		apidestinations.Serve(w, r, a.DB, p)
	},
	"GET canvas/api/github-apps": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		apiproviders.Serve(w, r, a.DB, p, a.Write.Effects, false)
	},
	"GET canvas/api/security/keys": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		apikeys.Handler{DB: a.DB, Effects: a.Write.Effects}.Serve(w, r, p)
	},
	"GET canvas/api/applications/{uuid}": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		apiapps.Serve(w, r, a.DB, p, "detail")
	},
	"GET canvas/api/deployments/{uuid}": func(a *webauth.App, w http.ResponseWriter, r *http.Request, p access.Principal) {
		apideploys.Detail(w, r, a.DB, p)
	},
}

func projectWriter(a *webauth.App) projects.Writer {
	return projects.Writer{DB: a.DB, Effects: a.Write.Effects, Audit: a.Crypt}
}

var canvasWrites = map[string]apiwrite.Handler{
	"GET canvas/api/github-apps/{github_app_id}/repositories":                         apiwritecreds.Repositories,
	"GET canvas/api/github-apps/{github_app_id}/repositories/{owner}/{repo}/branches": apiwritecreds.Branches,
	"POST canvas/api/applications/public":                                             apiwriteapps.Create(apiwriteapps.Public),
	"POST canvas/api/applications/private-github-app":                                 apiwriteapps.Create(apiwriteapps.GithubApp),
	"POST canvas/api/applications/private-deploy-key":                                 apiwriteapps.Create(apiwriteapps.DeployKey),
	"POST canvas/api/applications/dockerfile":                                         apiwriteapps.Create(apiwriteapps.Dockerfile),
	"POST canvas/api/applications/dockerimage":                                        apiwriteapps.Create(apiwriteapps.Image),
	"PATCH canvas/api/applications/{uuid}":                                            apiwriteapps.Update,
	"PATCH canvas/api/applications/{uuid}/envs/bulk":                                  apiwriteenvs.Bulk("application"),
	"POST canvas/api/services":                                                        apiwriteservices.Create,
	"PATCH canvas/api/services/{uuid}/envs/bulk":                                      apiwriteenvs.Bulk("service"),
	"POST canvas/api/databases/postgresql":                                            apiwritedatabases.Create("postgresql"),
	"POST canvas/api/databases/mysql":                                                 apiwritedatabases.Create("mysql"),
	"POST canvas/api/databases/mariadb":                                               apiwritedatabases.Create("mariadb"),
	"POST canvas/api/databases/mongodb":                                               apiwritedatabases.Create("mongodb"),
	"POST canvas/api/databases/redis":                                                 apiwritedatabases.Create("redis"),
	"POST canvas/api/databases/clickhouse":                                            apiwritedatabases.Create("clickhouse"),
	"POST canvas/api/databases/influxdb":                                              apiwritedatabases.Create("influxdb"),
	"POST canvas/api/databases/dragonfly":                                             apiwritedatabases.Create("dragonfly"),
	"POST canvas/api/databases/keydb":                                                 apiwritedatabases.Create("keydb"),
	"POST canvas/api/deploy":                                                          apiwritelife.Deploy,
}
