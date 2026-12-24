package main

import (
	"net/http"

	"app/internal/access"
	"app/internal/apidatabases"
	"go.laravel.com/routing"
)

func (a *api) registerDatabases(routes *routing.Router) {
	routes.Handle("GET /api/v1/databases", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apidatabases.List(w, r, a.db, a.write, p)
	}))
	routes.Handle("GET /api/v1/databases/{uuid}", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apidatabases.Show(w, r, a.db, p)
	}))
	routes.Handle("GET /api/v1/databases/{uuid}/storages", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apidatabases.Storages(w, r, a.db, p)
	}))
	routes.Handle("GET /api/v1/databases/{uuid}/imports/{activity_id}", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apidatabases.ImportStatus(w, r, a.db, p)
	}))
}
