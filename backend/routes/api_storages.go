package routes

import (
	"app/handlers/api/databases"
	"app/handlers/api/storages"
	"app/internal/api"
)

func storageRoutes(r *api.Router) {
	r.Get("/databases/{uuid}/backups", databases.Backups)
	r.Get("/databases/{uuid}/backups/{scheduled_backup_uuid}/executions", databases.BackupExecutions)
	r.Get("/applications/{uuid}/storages/{storage_uuid}/backups", databases.ApplicationStorageBackup)
	r.Get("/applications/{uuid}/storages/{storage_uuid}/backups/executions", databases.ApplicationStorageBackupExecutions)
	r.Get("/databases/{uuid}/storages/{storage_uuid}/backups", databases.DatabaseStorageBackup)
	r.Get("/databases/{uuid}/storages/{storage_uuid}/backups/executions", databases.DatabaseStorageBackupExecutions)
	r.Get("/services/{uuid}/storages/{storage_uuid}/backups", databases.ServiceStorageBackup)
	r.Get("/services/{uuid}/storages/{storage_uuid}/backups/executions", databases.ServiceStorageBackupExecutions)

	r.Write("POST /applications/{uuid}/storages", storages.Create("application"))
	r.Write("PATCH /applications/{uuid}/storages", storages.Update("application"))
	r.Write("DELETE /applications/{uuid}/storages/{storage_uuid}", storages.Delete("application"))
	r.Write("PUT /applications/{uuid}/storages/{storage_uuid}/backups", storages.SetBackup("application"))
	r.Write("DELETE /applications/{uuid}/storages/{storage_uuid}/backups", storages.DeleteBackup("application"))
	r.Write("POST /applications/{uuid}/storages/{storage_uuid}/backups/run", storages.RunBackup("application"))

	r.Write("POST /databases/{uuid}/storages", storages.Create("database"))
	r.Write("PATCH /databases/{uuid}/storages", storages.Update("database"))
	r.Write("DELETE /databases/{uuid}/storages/{storage_uuid}", storages.Delete("database"))
	r.Write("PUT /databases/{uuid}/storages/{storage_uuid}/backups", storages.SetBackup("database"))
	r.Write("DELETE /databases/{uuid}/storages/{storage_uuid}/backups", storages.DeleteBackup("database"))
	r.Write("POST /databases/{uuid}/storages/{storage_uuid}/backups/run", storages.RunBackup("database"))

	r.Write("POST /services/{uuid}/storages", storages.Create("service"))
	r.Write("PATCH /services/{uuid}/storages", storages.Update("service"))
	r.Write("DELETE /services/{uuid}/storages/{storage_uuid}", storages.Delete("service"))
	r.Write("PUT /services/{uuid}/storages/{storage_uuid}/backups", storages.SetBackup("service"))
	r.Write("DELETE /services/{uuid}/storages/{storage_uuid}/backups", storages.DeleteBackup("service"))
	r.Write("POST /services/{uuid}/storages/{storage_uuid}/backups/run", storages.RunBackup("service"))
}
