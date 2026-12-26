package main

import (
	"app/handlers/api/databases"
	databasespkg "app/internal/databases"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		for _, engine := range databasespkg.EngineNames() {
			a.handleWrite(routes, "POST /api/v1/databases/"+engine, databases.Create(engine))
		}
		a.handleWrite(routes, "PATCH /api/v1/databases/{uuid}", databases.Update)
		a.handleWrite(routes, "DELETE /api/v1/databases/{uuid}", databases.Delete)
		a.handleWrite(routes, "POST /api/v1/databases/{uuid}/start", databases.Start)
		a.handleWrite(routes, "POST /api/v1/databases/{uuid}/stop", databases.Stop)
		a.handleWrite(routes, "POST /api/v1/databases/{uuid}/restart", databases.Restart)
		a.handleWrite(routes, "GET /api/v1/databases/{uuid}/logs", databases.Logs)
		a.handleWrite(routes, "POST /api/v1/databases/{uuid}/imports", databases.Import)
		a.handleWrite(routes, "POST /api/v1/databases/{uuid}/imports/uploads", databases.UploadImport)
		a.handleWrite(routes, "POST /api/v1/databases/{uuid}/backups", databases.CreateBackup)
		a.handleWrite(routes, "PATCH /api/v1/databases/{uuid}/backups/{scheduled_backup_uuid}", databases.UpdateBackup)
		a.handleWrite(routes, "DELETE /api/v1/databases/{uuid}/backups/{scheduled_backup_uuid}", databases.DeleteBackup)
		a.handleWrite(routes, "DELETE /api/v1/databases/{uuid}/backups/{scheduled_backup_uuid}/executions/{execution_uuid}", databases.DeleteExecution)
	})
}
