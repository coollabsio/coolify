package main

import (
	"net/http"

	"app/handlers/api/databases"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *api) registerBackups(routes *routing.Router) {
	serve := func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		databases.ServeBackups(w, r, a.db, a.write, p)
	}
	routes.Handle("GET /api/v1/databases/{uuid}/backups", a.protected(serve))
	routes.Handle("GET /api/v1/databases/{uuid}/backups/{scheduled_backup_uuid}/executions", a.protected(serve))
	routes.Handle("GET /api/v1/applications/{uuid}/storages/{storage_uuid}/backups", a.protected(serve))
	routes.Handle("GET /api/v1/applications/{uuid}/storages/{storage_uuid}/backups/executions", a.protected(serve))
	routes.Handle("GET /api/v1/databases/{uuid}/storages/{storage_uuid}/backups", a.protected(serve))
	routes.Handle("GET /api/v1/databases/{uuid}/storages/{storage_uuid}/backups/executions", a.protected(serve))
	routes.Handle("GET /api/v1/services/{uuid}/storages/{storage_uuid}/backups", a.protected(serve))
	routes.Handle("GET /api/v1/services/{uuid}/storages/{storage_uuid}/backups/executions", a.protected(serve))
}
