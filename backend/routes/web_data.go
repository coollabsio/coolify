package routes

import (
	"app/handlers/web/backups"
	"app/handlers/web/files"
	"app/handlers/web/redirects"
	resources "app/handlers/web/resources"
	"app/handlers/web/sbom"
	"app/handlers/web/variables"
	"app/handlers/web/volumes"
	"app/internal/webauth"
)

// webDataRoutes are the pages for the data of a resource: variables, storages, files and backups.
func webDataRoutes(app *webauth.App) {
	// Environment variables and the secret manager
	app.Handle("project.application.environment-variables", variables.EnvironmentVariables.Show)
	app.Handle("project.database.environment-variables", variables.EnvironmentVariables.Show)
	app.Handle("project.service.environment-variables", variables.EnvironmentVariables.Show)
	action(app, every, "environment-variables.settings", resources.Action("manageEnvironment", variables.SaveSettings))
	action(app, every, "environment-variables.add", resources.Action("manageEnvironment", variables.Add))
	action(app, every, "environment-variables.bulk", resources.Action("manageEnvironment", variables.SaveDevView))
	action(app, every, "environment-variables.availability", resources.Action("manageEnvironment", variables.SaveAvailability))
	action(app, every, "environment-variables.hardcoded-copy", resources.Action("", variables.CopyHardcoded))
	action(app, every, "environment-variables.vault-keys", resources.Action("", variables.VaultKeys))
	action(app, every, "environment-variables.values", variables.OnVariable("view", variables.ShowValues))
	action(app, every, "environment-variables.copy", variables.OnVariable("view", variables.CopyValue))
	action(app, every, "environment-variables.update", variables.OnVariable("update", variables.Update))
	action(app, every, "environment-variables.lock", variables.OnVariable("update", variables.Lock))
	action(app, every, "environment-variables.delete", variables.OnVariable("delete", variables.Delete))
	action(app, every, "environment-variables.compose-default", variables.OnVariable("update", variables.UseComposeDefault))
	action(app, every, "secret-manager.token", resources.Action("update", variables.LinkToken))
	action(app, every, "secret-manager.settings", resources.Action("update", variables.SaveSecretSettings))
	action(app, every, "secret-manager.remove", resources.Action("update", variables.RemoveSource))
	action(app, every, "secret-manager.keys", resources.Action("update", variables.BrowseKeys))
	action(app, every, "secret-manager.reference", resources.Action("update", variables.AddReference))
	action(app, every, "secret-manager.import", resources.Action("update", variables.ImportKeys))

	// Persistent storage
	app.Handle("project.application.persistent-storage", volumes.PersistentStorage.Show)
	app.Handle("project.database.persistent-storage", volumes.PersistentStorage.Show)
	app.Handle("project.service.storages", volumes.PersistentStorage.Show)
	action(app, every, "persistent-storage.add-volume", volumes.OnMounts("update", volumes.AddVolume))
	action(app, every, "persistent-storage.add-file", volumes.OnMounts("update", volumes.AddFile))
	action(app, every, "persistent-storage.add-host-file", volumes.OnMounts("update", volumes.AddHostFile))
	action(app, every, "persistent-storage.add-directory", volumes.OnMounts("update", volumes.AddDirectory))
	action(app, every, "persistent-storage.volume-update", volumes.OnMounts("update", volumes.UpdateVolumes))
	action(app, every, "persistent-storage.volume-preview-suffix", volumes.OnMounts("update", volumes.SavePreviewSuffix))
	action(app, every, "persistent-storage.volume-delete", volumes.OnMounts("delete", volumes.DeleteVolume))
	action(app, every, "persistent-storage.existing-volumes", volumes.OnMounts("update", volumes.ListServerVolumes))
	action(app, []string{"application", "service"}, "persistent-storage.volume-usage", volumes.OnMounts("update", volumes.ShowVolumeUsage))
	action(app, every, "persistent-storage.file-save", volumes.OnFile("update", volumes.SaveFile))
	action(app, every, "persistent-storage.file-settings", volumes.OnFile("update", volumes.SaveFileSettings))
	action(app, every, "persistent-storage.file-convert", volumes.OnFile("update", volumes.ConvertFile))
	action(app, every, "persistent-storage.file-load", volumes.OnFile("update", volumes.LoadFile))
	action(app, every, "persistent-storage.file-delete", volumes.OnFile("delete", volumes.DeleteFile))
	action(app, every, "persistent-storage.file-variable-path", volumes.OnFile("update", volumes.UseVariablePath))

	// File browser
	action(app, every, "files", resources.Action("", files.Show))
	action(app, every, "files.load", files.Load)
	action(app, every, "files.list", files.List)
	action(app, every, "files.create", files.Create)
	action(app, every, "files.chmod", files.Chmod)
	action(app, every, "files.rename", files.Rename)
	action(app, every, "files.delete", files.Delete)
	action(app, every, "files.read", files.Read)
	action(app, every, "files.write", files.Write)
	action(app, every, "files.download", files.Download)
	action(app, every, "files.downloads", files.Downloads)
	// The limit is for the file and the other fields of the form.
	app.HandleUpload("project.application.files.upload", files.MaxUpload*1024+1<<20, files.Upload)
	app.HandleUpload("project.database.files.upload", files.MaxUpload*1024+1<<20, files.Upload)
	app.HandleUpload("project.service.files.upload", files.MaxUpload*1024+1<<20, files.Upload)
	app.Handle("project.files.download", files.Stream)

	// Software list of an image scan
	app.Handle("project.application.vulnerabilities.sbom", sbom.Download("application"))
	app.Handle("project.database.vulnerabilities.sbom", sbom.Download("database"))
	app.Handle("project.service.vulnerabilities.sbom", sbom.Download("service"))

	webBackupRoutes(app)
	webRedirectRoutes(app)
}

func webBackupRoutes(app *webauth.App) {
	// Downloads of backups
	app.Handle("download.backup", backups.DownloadBackup(backups.DatabaseBackup))
	app.Handle("download.volume-backup", backups.DownloadBackup(backups.VolumeBackup))

	// Backups of a database
	app.Handle("project.database.backup.index", backups.ShowDatabaseBackups)
	app.Handle("database.backups.executions", backups.OnDatabase("view", backups.ListExecutions))
	app.Handle("database.backups.executions.download-status", backups.OnDatabase("manageBackups", backups.DownloadStatus))
	app.Handle("database.backups.executions.download", backups.DownloadExecution)
	app.Handle("database.backups.executions.delete", backups.DeleteExecution)
	app.Handle("database.backups.executions.cleanup-failed", backups.OnDatabase("delete", backups.CleanFailed))
	app.Handle("database.backups.executions.cleanup-deleted", backups.OnDatabase("delete", backups.CleanDeleted))
	app.Handle("database.backups.schedules.create", backups.OnDatabase("manageBackups", backups.CreateSchedule))
	app.Handle("database.backups.custom-type", backups.OnDatabase("update", backups.SaveCustomType))
	app.Handle("database.backups.schedules.save", backups.OnSchedule("manageBackups", backups.SaveSchedule))
	app.Handle("database.backups.schedules.toggle", backups.OnSchedule("manageBackups", backups.ToggleSchedule))
	app.Handle("database.backups.schedules.toggle-s3", backups.OnSchedule("manageBackups", backups.ToggleStorage))
	app.Handle("database.backups.schedules.now", backups.OnSchedule("manageBackups", backups.BackupNow))
	app.Handle("database.backups.schedules.delete", backups.DeleteSchedule)

	// Import of a database
	app.Handle("database.import.state", backups.OnImport("view", backups.ImportState))
	app.Handle("database.import.command", backups.OnImport("view", backups.ImportCommand))
	app.Handle("database.import.activity", backups.OnImport("view", backups.ImportActivity))
	app.HandleSlow("database.import.check-file", backups.OnImport("update", backups.CheckServerFile))
	app.HandleSlow("database.import.check-s3", backups.OnImport("update", backups.CheckStorageFile))
	app.Handle("database.import.select-upload", backups.OnImport("update", backups.SelectUpload))
	app.HandleSlow("database.import.s3-upload.start", backups.OnImport("update", backups.MayUpload(backups.StartStorageUpload)))
	app.HandleSlow("database.import.s3-upload.complete", backups.OnImport("update", backups.MayUpload(backups.CompleteStorageUpload)))
	app.HandleSlow("database.import.s3-upload.abort", backups.OnImport("update", backups.MayUpload(backups.AbortStorageUpload)))
	app.HandleSlow("database.import.run", backups.OnImport("update", backups.RunImport))
	app.HandleUpload("upload.backup", webauth.MaxUpload, backups.UploadBackup)

	// Backups of the volumes and databases of an application or service
	app.Handle("project.application.backup.index", resources.Action("view", backups.ShowApplicationBackups))
	app.Handle("project.application.backup.show", backups.OnVolume("view", backups.ShowApplicationBackup))
	app.Handle("project.application.backup.executions", backups.OnVolume("view", backups.ShowApplicationBackup))
	app.Handle("project.application.backup.danger", backups.OnVolume("view", backups.ShowApplicationBackup))
	app.Handle("project.service.volume-backups.index", resources.Action("view", backups.ShowServiceBackups))
	app.Handle("project.service.volume-backups.show", backups.OnVolume("view", backups.RedirectToServiceBackups))
	app.Handle("project.service.volume-backups.executions", backups.OnVolume("view", backups.RedirectToServiceBackups))
	app.Handle("project.service.volume-backups.danger", backups.OnVolume("view", backups.RedirectToServiceBackups))
	app.Handle("project.service.database.backups", resources.Action("view", backups.ShowServiceDatabase))
	app.Handle("project.service.database.backup.show", resources.Action("view", backups.ShowServiceDatabase))
	app.Handle("project.service.database.backup.executions", resources.Action("view", backups.ShowServiceDatabase))
	app.Handle("project.service.database.backup.danger", resources.Action("view", backups.ShowServiceDatabase))
	app.Handle("project.application.backup.create", resources.Action("manageBackups", backups.CreateVolumeSchedule))
	app.Handle("project.application.backup.settings", backups.OnVolume("manageBackups", backups.SaveVolumeSchedule))
	app.Handle("project.application.backup.toggle", backups.OnVolume("manageBackups", backups.ToggleVolumeSchedule))
	app.Handle("project.application.backup.toggle-s3", backups.OnVolume("manageBackups", backups.ToggleVolumeStorage))
	app.Handle("project.application.backup.run", backups.OnVolume("manageBackups", backups.RunVolumeBackup))
	app.Handle("project.application.backup.destroy", backups.DeleteVolumeSchedule)
	app.Handle("project.application.backup.cleanup-failed", backups.OnVolume("delete", backups.CleanVolumeFailed))
	app.Handle("project.application.backup.cleanup-deleted", backups.OnVolume("delete", backups.CleanVolumeDeleted))
	app.Handle("project.application.backup.retry", backups.OnVolume("manageBackups", backups.RetryVolumeRecovery))
	app.Handle("project.application.backup.delete-execution", backups.DeleteVolumeExecution)
	app.Handle("project.application.backup.download", backups.DownloadVolumeExecution)
	app.Handle("project.service.volume-backups.create", resources.Action("manageBackups", backups.CreateVolumeSchedule))
	app.Handle("project.service.volume-backups.settings", backups.OnVolume("manageBackups", backups.SaveVolumeSchedule))
	app.Handle("project.service.volume-backups.toggle", backups.OnVolume("manageBackups", backups.ToggleVolumeSchedule))
	app.Handle("project.service.volume-backups.toggle-s3", backups.OnVolume("manageBackups", backups.ToggleVolumeStorage))
	app.Handle("project.service.volume-backups.run", backups.OnVolume("manageBackups", backups.RunVolumeBackup))
	app.Handle("project.service.volume-backups.destroy", backups.DeleteVolumeSchedule)
	app.Handle("project.service.volume-backups.cleanup-failed", backups.OnVolume("delete", backups.CleanVolumeFailed))
	app.Handle("project.service.volume-backups.cleanup-deleted", backups.OnVolume("delete", backups.CleanVolumeDeleted))
	app.Handle("project.service.volume-backups.retry", backups.OnVolume("manageBackups", backups.RetryVolumeRecovery))
	app.Handle("project.service.volume-backups.delete-execution", backups.DeleteVolumeExecution)
	app.Handle("project.service.volume-backups.download", backups.DownloadVolumeExecution)
	app.Handle("project.service.volume-backups.run-schedule", resources.Action("view", backups.RunServiceSchedule))
	app.Handle("resource.volume-backups.executions", backups.OnResource("view", backups.ListVolumeExecutions))
	app.Handle("resource.volume-backups.download-status", backups.OnResource("manageBackups", backups.VolumeDownloadStatus))
	app.Handle("resource.volume-backups.service-executions", backups.OnResource("view", backups.ListResourceExecutions))
	app.Handle("resource.volume-backups.service-executions.download", backups.DownloadResourceExecution)

	// Backup of the instance
	app.Handle("settings.backup", backups.ShowInstance)
	app.Handle("settings.backup.configure", backups.ConfigureInstance)
	app.Handle("settings.backup.description", backups.DescribeInstance)
	app.Handle("settings.backup.before-update", backups.SaveInstanceBeforeUpdate)
	app.Handle("settings.backup.schedule", backups.SaveInstanceSchedule)
	app.Handle("settings.backup.toggle", backups.ToggleInstanceSchedule)
	app.Handle("settings.backup.toggle-s3", backups.ToggleInstanceStorage)
	app.Handle("settings.backup.now", backups.BackupInstanceNow)
	app.Handle("settings.backup.executions", backups.ListInstanceExecutions)
	app.Handle("settings.backup.executions.cleanup-failed", backups.CleanInstanceFailed)
	app.Handle("settings.backup.executions.cleanup-deleted", backups.CleanInstanceDeleted)
	app.Handle("settings.backup.executions.delete", backups.DeleteInstanceExecution)
	app.Handle("settings.backup.executions.download", backups.DownloadInstanceExecution)
	app.Handle("settings.backup.executions.download-status", backups.InstanceDownloadStatus)
}

// webRedirectRoutes keep old links working.
func webRedirectRoutes(app *webauth.App) {
	app.Handle("project.database.import-backup", redirects.To("project.database.backup.index"))
	app.Handle("project.service.import-backup", redirects.To("project.service.volume-backups.index"))
	app.Handle("project.service.import-backup.database", redirects.To("project.service.database.backups"))
	app.Handle("project.service.database.import", redirects.To("project.service.database.backups"))
	app.Handle("GET project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}/backups/{backup_uuid}/s3", redirects.To("project.application.backup.show"))
	app.Handle("GET project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}/backups/{backup_uuid}/retention", redirects.To("project.application.backup.show"))
	app.Handle("GET project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}/servers", redirects.To("project.application.scaling"))
	app.Handle("GET project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/storage-backups/{backup_uuid}/s3", redirects.To("project.service.volume-backups.show"))
	app.Handle("GET project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/storage-backups/{backup_uuid}/retention", redirects.To("project.service.volume-backups.show"))
	app.Handle("GET project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/{stack_service_uuid}/backups/{backup_uuid}/s3", redirects.To("project.service.database.backup.show"))
	app.Handle("GET project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/{stack_service_uuid}/backups/{backup_uuid}/retention", redirects.To("project.service.database.backup.show"))
	app.Handle("GET project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}/backups/{backup_uuid}/{section?}", redirects.DatabaseBackup)
	// The tabs of the dashboard were pages before.
	app.Handle("GET security", redirects.DashboardTab("security"))
	app.Handle("GET vulnerabilities", redirects.DashboardTab("vulnerabilities"))
	app.Handle("GET backups", redirects.DashboardTab("backups"))
}
