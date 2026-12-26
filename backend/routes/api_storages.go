package routes

import (
	"app/handlers/api/databases"
	apistorages "app/handlers/api/storages"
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

	for _, kind := range []string{"application", "database", "service"} {
		storages := "/" + kind + "s/{uuid}/storages"
		r.Write("POST "+storages, apistorages.Create(kind))
		r.Write("PATCH "+storages, apistorages.Update(kind))
		r.Write("DELETE "+storages+"/{storage_uuid}", apistorages.Delete(kind))
		r.Write("PUT "+storages+"/{storage_uuid}/backups", apistorages.SetBackup(kind))
		r.Write("DELETE "+storages+"/{storage_uuid}/backups", apistorages.DeleteBackup(kind))
		r.Write("POST "+storages+"/{storage_uuid}/backups/run", apistorages.RunBackup(kind))
	}
}
