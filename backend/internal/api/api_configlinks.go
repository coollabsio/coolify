package api

import (
	"net/http"

	"app/handlers/api/config"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterConfigLinks(routes *routing.Router) {
	routes.Handle("GET /api/v1/config/links/{uuid}", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		config.Serve(w, r, a.DB, p, false)
	}))
	routes.Handle("GET /api/v1/config/links/{uuid}/revisions", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		config.Serve(w, r, a.DB, p, true)
	}))
}
