package main

import (
	"net/http"

	"app/internal/access"
	"app/internal/apimetrics"
	"go.laravel.com/routing"
)

func (a *api) registerMetrics(routes *routing.Router) {
	read := func(kind string, traffic bool) http.HandlerFunc {
		return a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
			apimetrics.Serve(w, r, a.db, p, kind, traffic)
		})
	}
	routes.Handle("GET /api/v1/servers/{uuid}/metrics", read("Server", false))
	routes.Handle("GET /api/v1/applications/{uuid}/metrics", read("Application", false))
	routes.Handle("GET /api/v1/databases/{uuid}/metrics", read("Database", false))
	routes.Handle("GET /api/v1/applications/{uuid}/traffic", read("Application", true))
	routes.Handle("GET /api/v1/services/{uuid}/traffic", read("Service", true))
}
