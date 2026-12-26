package api

import (
	"net/http"

	"app/handlers/api/resources"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterResources(routes *routing.Router) {
	routes.Handle("GET /api/v1/resources", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		resources.Serve(w, r, a.DB, p)
	}))
}
