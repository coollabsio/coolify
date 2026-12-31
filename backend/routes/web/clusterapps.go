package web

import (
	"app/handlers/web/clusterapps"
	"app/internal/webauth"
)

// webClusterApplicationRoutes are the pages of an application on a cluster. The layout routes are with those of the other resources.
func webClusterApplicationRoutes(app *webauth.App) {
	app.Handle("project.cluster-application.show", clusterapps.Show)
	app.Handle("project.cluster-application.deployments", clusterapps.Show)
	app.Handle("project.cluster-application.deployment.show", clusterapps.Show)
	app.Handle("project.cluster-application.build.show", clusterapps.Show)
	app.Handle("project.cluster-application.builds.cancel", clusterapps.CancelBuild)
	app.Handle("project.cluster-application.deployments.rollback", clusterapps.Rollback)
	app.Handle("project.cluster-application.advanced", clusterapps.Show)
	app.Handle("project.cluster-application.advanced.deployment", clusterapps.SaveDeploymentSettings)
	app.Handle("project.cluster-application.advanced.git-options", clusterapps.SaveGitOptions)
	app.Handle("project.cluster-application.webhooks", clusterapps.Show)
	app.Handle("project.cluster-application.webhooks.save", clusterapps.SaveWebhooks)
	app.Handle("project.cluster-application.webhooks.generate", clusterapps.GenerateWebhook)
	app.Handle("project.cluster-application.logs", clusterapps.Show)
	app.Handle("project.cluster-application.danger", clusterapps.Show)
	app.Handle("project.cluster-application.danger.delete", clusterapps.Delete)
	app.Handle("project.cluster-application.danger.delete-from-coolify-only", clusterapps.DeleteFromCoolifyOnly)
	app.Handle("project.cluster-application.general.details", clusterapps.SaveDetails)
	app.Handle("project.cluster-application.general.configuration", clusterapps.SaveConfiguration)
	app.Handle("project.cluster-application.git-source", clusterapps.Show)
	app.HandleSlow("project.cluster-application.git-source.save", clusterapps.SaveGitSource) // It reads the repository.
	app.Handle("project.cluster-application.domains", clusterapps.Show)
	app.Handle("project.cluster-application.domains.add", clusterapps.AddDomain)
	app.Handle("project.cluster-application.domains.update", clusterapps.UpdateDomain)
	app.Handle("project.cluster-application.domains.remove", clusterapps.RemoveDomain)
	app.Handle("project.cluster-application.domains.generate", clusterapps.GenerateDomain)
	app.Handle("project.cluster-application.domains.redirects", clusterapps.SaveRedirects)
	app.Handle("project.cluster-application.domains.internal-dns-name", clusterapps.SaveInternalDNSName)
	app.Handle("project.cluster-application.domains.options", clusterapps.SaveOptions)
	app.Handle("project.cluster-application.domains.options.password", clusterapps.GenerateBasicAuthPassword)

	app.Handle("project.cluster-application.ports", clusterapps.Show)
	app.Handle("project.cluster-application.ports.publish", clusterapps.PublishPort)
	app.Handle("project.cluster-application.ports.remove", clusterapps.RemovePort)
	app.Handle("project.cluster-application.ports.outbound", clusterapps.SaveOutbound)

	app.Handle("project.cluster-application.environment-variables", clusterapps.Show)
	app.Handle("project.cluster-application.environment-variables.settings", clusterapps.SaveEnvSettings)
	app.Handle("project.cluster-application.environment-variables.add", clusterapps.AddEnv)
	app.Handle("project.cluster-application.environment-variables.bulk", clusterapps.SaveEnvBulk)
	app.Handle("project.cluster-application.environment-variables.availability", clusterapps.SaveEnvAvailability)
	app.Handle("project.cluster-application.environment-variables.hardcoded-copy", clusterapps.EnvHardcodedCopy)
	app.Handle("project.cluster-application.environment-variables.vault-keys", clusterapps.EnvVaultKeys)
	app.Handle("project.cluster-application.environment-variables.values", clusterapps.EnvValues)
	app.Handle("project.cluster-application.environment-variables.copy", clusterapps.EnvCopy)
	app.Handle("project.cluster-application.environment-variables.update", clusterapps.EnvUpdate)
	app.Handle("project.cluster-application.environment-variables.lock", clusterapps.EnvLock)
	app.Handle("project.cluster-application.environment-variables.delete", clusterapps.EnvDelete)
	app.Handle("project.cluster-application.environment-variables.compose-default", clusterapps.EnvComposeDefault)

	app.Handle("project.cluster-application.storage", clusterapps.Show)
	app.Handle("project.cluster-application.storage.volume.add", clusterapps.AddVolume)
	app.Handle("project.cluster-application.storage.volume.remove", clusterapps.RemoveVolume)
	app.Handle("project.cluster-application.storage.volume.delete-data", clusterapps.DeleteVolumeData)
	app.Handle("project.cluster-application.storage.volume.delete-copy", clusterapps.DeleteVolumeCopy)
	app.Handle("project.cluster-application.storage.file.add", clusterapps.AddFile)
	app.Handle("project.cluster-application.storage.file.save", clusterapps.SaveFile)
	app.Handle("project.cluster-application.storage.file.remove", clusterapps.RemoveFile)

	app.Handle("project.cluster-application.healthcheck", clusterapps.Show)
	app.Handle("project.cluster-application.healthcheck.save", clusterapps.SaveHealthCheck)
	app.Handle("project.cluster-application.healthcheck.toggle", clusterapps.ToggleHealthCheck)

	app.Handle("project.cluster-application.resource-limits", clusterapps.Show)
	app.Handle("project.cluster-application.resource-limits.save", clusterapps.SaveResources)

	app.HandleSlow("resource.cluster-logs.read", clusterapps.ReadLogs)
	app.HandleSlow("resource.cluster-logs.copy", clusterapps.CopyLogs)
	app.HandleSlow("resource.cluster-logs.download", clusterapps.DownloadLogs)
}
