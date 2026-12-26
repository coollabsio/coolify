package api

import (
	"net/http"

	"app/handlers/api/databases"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterBackups(routes *routing.Router) {
	serve := func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		databases.ServeBackups(w, r, a.DB, a.Write, p)
	}
	routes.Handle("GET /api/v1/databases/{uuid}/backups", a.Protected(serve))
	routes.Handle("GET /api/v1/databases/{uuid}/backups/{scheduled_backup_uuid}/executions", a.Protected(serve))
	routes.Handle("GET /api/v1/applications/{uuid}/storages/{storage_uuid}/backups", a.Protected(serve))
	routes.Handle("GET /api/v1/applications/{uuid}/storages/{storage_uuid}/backups/executions", a.Protected(serve))
	routes.Handle("GET /api/v1/databases/{uuid}/storages/{storage_uuid}/backups", a.Protected(serve))
	routes.Handle("GET /api/v1/databases/{uuid}/storages/{storage_uuid}/backups/executions", a.Protected(serve))
	routes.Handle("GET /api/v1/services/{uuid}/storages/{storage_uuid}/backups", a.Protected(serve))
	routes.Handle("GET /api/v1/services/{uuid}/storages/{storage_uuid}/backups/executions", a.Protected(serve))
}
