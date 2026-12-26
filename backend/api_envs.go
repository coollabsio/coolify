package main

import (
	"net/http"

	"app/handlers/api/variables"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *api) registerEnvs(routes *routing.Router) {
	envs := func(kind string) http.HandlerFunc {
		return a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
			variables.List(w, r, a.db, p, kind, a.effects, a.cloud)
		})
	}
	routes.Handle("GET /api/v1/team/envs", envs("team"))
	routes.Handle("GET /api/v1/projects/{uuid}/envs", envs("project"))
	routes.Handle("GET /api/v1/projects/{uuid}/environments/{environment_name_or_uuid}/envs", envs("environment"))
	routes.Handle("GET /api/v1/servers/{uuid}/envs", envs("server"))
	routes.Handle("GET /api/v1/applications/{uuid}/envs", envs("application"))
	routes.Handle("GET /api/v1/databases/{uuid}/envs", envs("database"))
	routes.Handle("GET /api/v1/services/{uuid}/envs", envs("service"))
}
