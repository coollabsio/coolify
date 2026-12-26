package api

import (
	"net/http"

	"app/handlers/api/databases"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterDatabases(routes *routing.Router) {
	routes.Handle("GET /api/v1/databases", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		databases.List(w, r, a.DB, a.Write, p)
	}))
	routes.Handle("GET /api/v1/databases/{uuid}", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		databases.Show(w, r, a.DB, p)
	}))
	routes.Handle("GET /api/v1/databases/{uuid}/storages", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		databases.Storages(w, r, a.DB, p)
	}))
	routes.Handle("GET /api/v1/databases/{uuid}/imports/{activity_id}", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		databases.ImportStatus(w, r, a.DB, p)
	}))
}
