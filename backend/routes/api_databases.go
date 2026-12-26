package routes

import (
	"app/handlers/api/databases"
	"app/internal/api"
	databasespkg "app/internal/databases"
)

func databaseRoutes(r *api.Router) {
	r.Get("/databases", func(c *api.Context) {
		databases.List(c.W, c.R, c.DB, c.Write, c.P)
	})
	r.Get("/databases/{uuid}", func(c *api.Context) {
		databases.Show(c.W, c.R, c.DB, c.P)
	})
	r.Get("/databases/{uuid}/storages", func(c *api.Context) {
		databases.Storages(c.W, c.R, c.DB, c.P)
	})
	r.Get("/databases/{uuid}/imports/{activity_id}", func(c *api.Context) {
		databases.ImportStatus(c.W, c.R, c.DB, c.P)
	})

	for _, engine := range databasespkg.EngineNames() {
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
