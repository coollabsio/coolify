package main

import (
	"app/handlers/api/applications"
	"app/internal/access"
	"go.laravel.com/routing"
	"net/http"
)

func (a *api) registerApps(routes *routing.Router) {
	route := func(kind string) http.HandlerFunc {
		return a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
			applications.Serve(w, r, a.db, p, kind)
		})
	}
	routes.Handle("GET /api/v1/applications", route("list"))
	routes.Handle("GET /api/v1/applications/{uuid}", route("detail"))
	routes.Handle("GET /api/v1/applications/{uuid}/storages", route("storages"))
	routes.Handle("GET /api/v1/applications/{uuid}/destinations", route("destinations"))
}
