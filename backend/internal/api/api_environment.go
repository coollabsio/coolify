package api

import (
	"net/http"

	"app/handlers/api/projects"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterEnvironment(routes *routing.Router) {
	routes.Handle("GET /api/v1/projects/{uuid}/{environment_name_or_uuid}", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		projects.ShowEnvironment(w, r, a.DB, p)
	}))
}
