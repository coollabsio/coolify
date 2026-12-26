package api

import (
	"net/http"

	"app/handlers/api/cloudproviders"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterProviders(routes *routing.Router) {
	read := a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		cloudproviders.Serve(w, r, a.DB, p, a.Effects, a.Cloud)
	})
	routes.Handle("GET /api/v1/github-apps", read)
	routes.Handle("GET /api/v1/gitlab-apps", read)
	routes.Handle("GET /api/v1/gitea-apps", read)
	routes.Handle("GET /api/v1/cloud-tokens", read)
	routes.Handle("GET /api/v1/cloud-tokens/{uuid}", read)
	routes.Handle("GET /api/v1/cloud-init-scripts", read)
	routes.Handle("GET /api/v1/cloud-init-scripts/{uuid}", read)
}
