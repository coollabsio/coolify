package main

import (
	"net/http"

	"app/internal/access"
	"app/internal/apiservices"
	"go.laravel.com/routing"
)

func (a *api) registerServices(routes *routing.Router) {
	handle := func(endpoint string) http.HandlerFunc {
		return a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
			apiservices.Serve(w, r, a.db, p, endpoint)
		})
	}
	routes.Handle("GET /api/v1/services", handle("list"))
	routes.Handle("GET /api/v1/services/{uuid}", handle("service"))
	routes.Handle("GET /api/v1/services/{uuid}/applications", handle("applications"))
	routes.Handle("GET /api/v1/services/{uuid}/applications/{app_uuid}", handle("applications"))
	routes.Handle("GET /api/v1/services/{uuid}/databases", handle("databases"))
	routes.Handle("GET /api/v1/services/{uuid}/databases/{database_uuid}", handle("databases"))
	routes.Handle("GET /api/v1/services/{uuid}/storages", handle("storages"))
	routes.Handle("GET /api/v1/services/{uuid}/activities/{activity_id}", handle("activity"))
	routes.Handle("GET /api/v1/services/{uuid}/databases/{database_uuid}/imports/{activity_id}", handle("import"))
}
