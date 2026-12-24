package main

import (
	"app/internal/apiwritedatabases"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		for _, engine := range apiwritedatabases.Engines() {
			a.handleWrite(routes, "POST /api/v1/databases/"+engine, apiwritedatabases.Create(engine))
		}
		a.handleWrite(routes, "PATCH /api/v1/databases/{uuid}", apiwritedatabases.Update)
		a.handleWrite(routes, "DELETE /api/v1/databases/{uuid}", apiwritedatabases.Delete)
		a.handleWrite(routes, "POST /api/v1/databases/{uuid}/start", apiwritedatabases.Start)
		a.handleWrite(routes, "POST /api/v1/databases/{uuid}/stop", apiwritedatabases.Stop)
		a.handleWrite(routes, "POST /api/v1/databases/{uuid}/restart", apiwritedatabases.Restart)
		a.handleWrite(routes, "GET /api/v1/databases/{uuid}/logs", apiwritedatabases.Logs)
		a.handleWrite(routes, "POST /api/v1/databases/{uuid}/imports", apiwritedatabases.Import)
		a.handleWrite(routes, "POST /api/v1/databases/{uuid}/imports/uploads", apiwritedatabases.UploadImport)
		a.handleWrite(routes, "POST /api/v1/databases/{uuid}/backups", apiwritedatabases.CreateBackup)
		a.handleWrite(routes, "PATCH /api/v1/databases/{uuid}/backups/{scheduled_backup_uuid}", apiwritedatabases.UpdateBackup)
		a.handleWrite(routes, "DELETE /api/v1/databases/{uuid}/backups/{scheduled_backup_uuid}", apiwritedatabases.DeleteBackup)
		a.handleWrite(routes, "DELETE /api/v1/databases/{uuid}/backups/{scheduled_backup_uuid}/executions/{execution_uuid}", apiwritedatabases.DeleteExecution)
	})
}
