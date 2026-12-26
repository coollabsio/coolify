package main

import (
	"net/http"

	"app/handlers/api/config"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *api) registerConfigLinks(routes *routing.Router) {
	routes.Handle("GET /api/v1/config/links/{uuid}", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		config.Serve(w, r, a.db, p, false)
	}))
	routes.Handle("GET /api/v1/config/links/{uuid}/revisions", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		config.Serve(w, r, a.db, p, true)
	}))
}
