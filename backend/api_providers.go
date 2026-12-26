package main

import (
	"net/http"

	"app/handlers/api/cloudproviders"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *api) registerProviders(routes *routing.Router) {
	read := a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		cloudproviders.Serve(w, r, a.db, p, a.effects, a.cloud)
	})
	routes.Handle("GET /api/v1/github-apps", read)
	routes.Handle("GET /api/v1/gitlab-apps", read)
	routes.Handle("GET /api/v1/gitea-apps", read)
	routes.Handle("GET /api/v1/cloud-tokens", read)
	routes.Handle("GET /api/v1/cloud-tokens/{uuid}", read)
	routes.Handle("GET /api/v1/cloud-init-scripts", read)
	routes.Handle("GET /api/v1/cloud-init-scripts/{uuid}", read)
}
