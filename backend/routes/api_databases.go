package routes

import (
	"app/handlers/api/databases"
	"app/internal/api"
	engines "app/internal/databases"
)

func databaseRoutes(r *api.Router) {
	r.Get("/databases", databases.Index)
	r.Get("/databases/{uuid}", databases.Show)
	r.Get("/databases/{uuid}/storages", databases.Storages)
	r.Get("/databases/{uuid}/imports/{activity_id}", databases.ImportStatus)

	for _, engine := range engines.EngineNames() {
		r.Write("POST /databases/"+engine, databases.Create(engine))
	}
	r.Write("PATCH /databases/{uuid}", databases.Update)
	r.Write("DELETE /databases/{uuid}", databases.Delete)
	r.Write("POST /databases/{uuid}/start", databases.Start)
	r.Write("POST /databases/{uuid}/stop", databases.Stop)
	r.Write("POST /databases/{uuid}/restart", databases.Restart)
	r.Write("GET /databases/{uuid}/logs", databases.Logs)
	r.Write("POST /databases/{uuid}/imports", databases.Import)
	r.Write("POST /databases/{uuid}/imports/uploads", databases.UploadImport)
	r.Write("POST /databases/{uuid}/backups", databases.CreateBackup)
	r.Write("PATCH /databases/{uuid}/backups/{scheduled_backup_uuid}", databases.UpdateBackup)
	r.Write("DELETE /databases/{uuid}/backups/{scheduled_backup_uuid}", databases.DeleteBackup)
	r.Write("DELETE /databases/{uuid}/backups/{scheduled_backup_uuid}/executions/{execution_uuid}", databases.DeleteExecution)
}
