// Package routes lists the routes of the API, the webhooks and the MCP server, with the handler of each. routes/web has the web pages.
package routes

import (
	"app/handlers/api/applications"
	"app/handlers/api/audit"
	"app/handlers/api/cloudproviders"
	"app/handlers/api/clusterapplications"
	"app/handlers/api/config"
	"app/handlers/api/credentials"
	"app/handlers/api/databases"
	"app/handlers/api/deployments"
	"app/handlers/api/destinations"
	"app/handlers/api/dns"
	"app/handlers/api/export"
	"app/handlers/api/metrics"
	"app/handlers/api/nodes"
	"app/handlers/api/projects"
	"app/handlers/api/resources"
	"app/handlers/api/secrets"
	"app/handlers/api/servers"
	"app/handlers/api/services"
	"app/handlers/api/storages"
	"app/handlers/api/system"
	"app/handlers/api/tags"
	"app/handlers/api/tasks"
	"app/handlers/api/teams"
	"app/handlers/api/variables"
	"app/handlers/api/vulnerabilities"
	"app/handlers/api/workers"
	"app/internal/api"
	settings "app/internal/config"
	engines "app/internal/databases"
)

// API registers the REST API below /api/v1. The method of the router says which checks and which setting a route has.
func API(r *api.Router) {
	applicationRoutes(r)
	auditRoutes(r)
	cloudProviderRoutes(r)
	clusterRoutes(r)
	configRoutes(r)
	credentialRoutes(r)
	databaseRoutes(r)
	deploymentRoutes(r)
	destinationRoutes(r)
	dnsRoutes(r)
	exportRoutes(r)
	metricRoutes(r)
	projectRoutes(r)
	resourceRoutes(r)
	secretRoutes(r)
	serverRoutes(r)
	serviceRoutes(r)
	storageRoutes(r)
	systemRoutes(r)
	tagRoutes(r)
	taskRoutes(r)
	teamRoutes(r)
	variableRoutes(r)
	vulnerabilityRoutes(r)
	workerRoutes(r)
}

func applicationRoutes(r *api.Router) {
	r.Get("/applications", applications.Index)
	r.Get("/applications/{uuid}", applications.Show)
	r.Get("/applications/{uuid}/storages", applications.Storages)
	r.Get("/applications/{uuid}/destinations", applications.Destinations)
	r.Get("/applications/{uuid}/previews", applications.Previews)
	r.Get("/applications/{uuid}/previews/{pull_request_id}", applications.ShowPreview)

	r.Write("POST /applications/public", applications.Create(applications.Public))
	r.Write("POST /applications/private-deploy-key", applications.Create(applications.DeployKey))
	r.Write("POST /applications/private-github-app", applications.Create(applications.GithubApp))
	r.Write("POST /applications/private-gitea-app", applications.Create(applications.GiteaApp))
	r.Write("POST /applications/dockerfile", applications.Create(applications.Dockerfile))
	r.Write("POST /applications/dockerimage", applications.Create(applications.Image))
	r.Write("POST /applications/archive", applications.CreateArchiveSite)
	r.Write("POST /applications/archive/uploads", applications.UploadArchive)
	r.Write("POST /applications/archive/uploads/s3", applications.PrepareArchiveUpload)
	r.Write("POST /applications/{uuid}/archive", applications.DeployArchive)
	r.Write("PATCH /applications/{uuid}", applications.Update)
	r.Write("DELETE /applications/{uuid}", applications.Delete)

	r.Write("POST /applications/{uuid}/start", applications.Start)
	r.Write("POST /applications/{uuid}/restart", applications.Restart)
	r.Write("POST /applications/{uuid}/stop", applications.Stop)
	r.Write("POST /applications/{uuid}/rollback", applications.Rollback)
	r.Write("GET /applications/{uuid}/rollback-images", applications.RollbackImages)
	r.Write("POST /applications/{uuid}/destinations", applications.AddDestination)
	r.Write("DELETE /applications/{uuid}/destinations/{destination_uuid}", applications.RemoveDestination)
	r.Write("POST /applications/{uuid}/destinations/{destination_uuid}/deploy", applications.DeployDestination)
	r.Write("POST /applications/{uuid}/previews", applications.CreatePreview)
	r.Write("PATCH /applications/{uuid}/previews/{pull_request_id}", applications.UpdatePreview)
	r.Write("DELETE /applications/{uuid}/previews/{pull_request_id}", applications.DeletePreview)
	r.Write("POST /applications/{uuid}/previews/{pull_request_id}/approve", applications.ApprovePreview)
	r.Write("GET /applications/{uuid}/logs", applications.Logs)
	r.Write("GET /applications/{uuid}/previews/{pull_request_id}/logs", applications.PreviewLogs)
	r.Terminal("POST /applications/{uuid}/exec", applications.Exec)
}

func auditRoutes(r *api.Router) {
	r.Get("/audit-events", audit.Index)
}

func cloudProviderRoutes(r *api.Router) {
	r.Get("/cloud-tokens", cloudproviders.ListTokens)
	r.Get("/cloud-tokens/{uuid}", cloudproviders.ShowToken)
	r.Get("/cloud-init-scripts", cloudproviders.ListScripts)
	r.Get("/cloud-init-scripts/{uuid}", cloudproviders.ShowScript)

	r.Write("POST /cloud-tokens", cloudproviders.CreateToken)
	r.Write("PATCH /cloud-tokens/{uuid}", cloudproviders.UpdateToken)
	r.Write("DELETE /cloud-tokens/{uuid}", cloudproviders.DeleteToken)
	r.Write("POST /cloud-tokens/{uuid}/validate", cloudproviders.ValidateToken)
	r.Write("POST /cloud-init-scripts", cloudproviders.CreateScript)
	r.Write("PATCH /cloud-init-scripts/{uuid}", cloudproviders.UpdateScript)
	r.Write("DELETE /cloud-init-scripts/{uuid}", cloudproviders.DeleteScript)

	r.Write("POST /servers/hetzner", cloudproviders.CreateServer("hetzner"))
	r.Write("POST /servers/digitalocean", cloudproviders.CreateServer("digitalocean"))
	r.Write("POST /servers/vultr", cloudproviders.CreateServer("vultr"))
	r.Write("POST /servers/hostinger", cloudproviders.CreateServer("hostinger"))
	// What each provider offers, for example "GET /hetzner/locations".
	for provider, lists := range cloudproviders.Lists {
		for _, list := range lists {
			r.Write("GET /"+provider+"/"+list.Path, list.Handler(provider))
		}
	}
}

// clusterRoutes read through a unit, because the status of an application needs one.
func clusterRoutes(r *api.Router) {
	r.Write("GET /clusters", nodes.InUse(nodes.Clusters))
	r.Write("GET /clusters/{uuid}", nodes.InUse(nodes.ShowCluster))
	r.Write("GET /nodes", nodes.InUse(nodes.Index))
	r.Write("GET /nodes/{uuid}", nodes.InUse(nodes.Show))
	r.Write("PATCH /nodes/{uuid}/roles", nodes.InUse(nodes.Roles))

	r.Write("GET /cluster-applications", nodes.InUse(clusterapplications.Index))
	r.Write("GET /cluster-applications/{uuid}", nodes.InUse(clusterapplications.Show))
	r.Write("PATCH /cluster-applications/{uuid}/domains", nodes.InUse(clusterapplications.Domains))
	r.Write("GET /cluster-applications/{uuid}/logs", nodes.InUse(clusterapplications.Logs))
	r.Write("POST /cluster-applications/docker-image", nodes.Enabled(clusterapplications.CreateDockerImage))
	r.Write("POST /cluster-applications/{uuid}/deploy", nodes.InUse(clusterapplications.Deploy))
	r.Write("POST /cluster-applications/{uuid}/start", nodes.InUse(clusterapplications.Deploy))
	r.Write("POST /cluster-applications/{uuid}/stop", nodes.InUse(clusterapplications.Stop))
	r.Write("POST /cluster-applications/{uuid}/restart", nodes.InUse(clusterapplications.Restart))
	r.Write("DELETE /cluster-applications/{uuid}", nodes.InUse(clusterapplications.Delete))
}

func configRoutes(r *api.Router) {
	r.Get("/config/links/{uuid}", config.ShowLink)
	r.Get("/config/links/{uuid}/revisions", config.LinkRevisions)

	r.Write("POST /config/links", config.CreateLink)
	r.Write("PATCH /config/links/{uuid}", config.UpdateLink)
	r.Write("DELETE /config/links/{uuid}", config.DeleteLink)
	r.Write("POST /config/links/{uuid}/suspend", config.SuspendLink)
	r.Write("POST /config/links/{uuid}/resume", config.ResumeLink)
	r.Write("POST /config/links/{uuid}/apply", config.ApplyLink)
	r.Write("POST /environments/{uuid}/config/plan", config.PlanEnvironment)
	r.Write("POST /environments/{uuid}/config/template", config.CreateTemplate)
	r.Write("POST /environments/{uuid}/config/template/plan", config.PlanTemplate)
	r.Write("POST /config/revisions/{uuid}/retry", config.RetryRevision)
	r.Write("POST /config/revisions/{uuid}/release", config.ReleaseRevision)
	r.Write("POST /config/revisions/{uuid}/approve", config.ApproveRevision)
}

func credentialRoutes(r *api.Router) {
	r.Get("/github-apps", credentials.ListGithub)
	r.Write("POST /github-apps", credentials.CreateGithub)
	r.Write("PATCH /github-apps/{github_app_id}", credentials.UpdateGithub)
	r.Write("DELETE /github-apps/{github_app_id}", credentials.DeleteGithub)
	r.Write("GET /github-apps/{github_app_id}/repositories", credentials.Repositories)
	r.Write("GET /github-apps/{github_app_id}/repositories/{owner}/{repo}/branches", credentials.Branches)

	r.Get("/gitlab-apps", credentials.ListGitlab)
	r.Write("POST /gitlab-apps", credentials.CreateGitlab)
	r.Write("PATCH /gitlab-apps/{gitlab_app_id}", credentials.UpdateGitlab)
	r.Write("DELETE /gitlab-apps/{gitlab_app_id}", credentials.DeleteGitlab)
	r.Get("/gitea-apps", credentials.ListGitea)

	r.Get("/security/keys", credentials.ListKeys)
	r.Get("/security/keys/{uuid}", credentials.ShowKey)
	r.Write("POST /security/keys", credentials.CreateKey)
	r.Write("PATCH /security/keys/{uuid}", credentials.UpdateKey)
	r.Write("DELETE /security/keys/{uuid}", credentials.DeleteKey)

	r.Get("/security/integration-tokens", credentials.ListIntegrations)
	r.Get("/security/integration-tokens/{uuid}", credentials.ShowIntegration)
	r.Write("POST /security/integration-tokens", credentials.CreateIntegration)
	r.Write("PATCH /security/integration-tokens/{uuid}", credentials.UpdateIntegration)
	r.Write("DELETE /security/integration-tokens/{uuid}", credentials.DeleteIntegration)
	r.Write("POST /security/integration-tokens/{uuid}/sync-zones", credentials.SyncZones)

	r.Get("/s3-storages", credentials.ListStorages)
	r.Get("/s3-storages/{uuid}", credentials.ShowStorage)
	r.Write("POST /s3-storages", credentials.CreateStorage)
	r.Write("PATCH /s3-storages/{uuid}", credentials.UpdateStorage)
	r.Write("DELETE /s3-storages/{uuid}", credentials.DeleteStorage)
	r.Write("POST /s3-storages/{uuid}/validate", credentials.ValidateStorage)

	r.TokenExchange("POST /auth/oidc/token", credentials.ExchangeOIDCToken)
}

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

func deploymentRoutes(r *api.Router) {
	r.Get("/deployments", deployments.Index)
	r.Get("/deployments/{uuid}", deployments.Show)
	r.Get("/deployments/applications/{uuid}", deployments.History)
	r.Write("POST /deploy", deployments.Deploy)
	r.Write("POST /deployments/{uuid}/cancel", deployments.Cancel)
}

func destinationRoutes(r *api.Router) {
	r.Get("/destinations", destinations.Index)
	r.Get("/destinations/{uuid}", destinations.Show)
	r.Get("/servers/{server_uuid}/destinations", destinations.OfServer)
	r.Write("POST /servers/{server_uuid}/destinations", destinations.Create)
	r.Write("PATCH /destinations/{uuid}", destinations.Update)
	r.Write("DELETE /destinations/{uuid}", destinations.Delete)
}

func dnsRoutes(r *api.Router) {
	r.Get("/dns/zones", dns.Zones)
	r.Get("/applications/{uuid}/dns", dns.Application)
	r.Get("/services/{uuid}/dns", dns.Service)

	r.Write("POST /applications/{uuid}/dns", dns.CreateDNS("application"))
	r.Write("POST /applications/{uuid}/dns/replace", dns.ReplaceDNS("application"))
	r.Write("DELETE /applications/{uuid}/dns/{hostname}", dns.ReleaseDNS("application"))

	r.Write("POST /services/{uuid}/dns", dns.CreateDNS("service"))
	r.Write("POST /services/{uuid}/dns/replace", dns.ReplaceDNS("service"))
	r.Write("DELETE /services/{uuid}/dns/{hostname}", dns.ReleaseDNS("service"))
}

func exportRoutes(r *api.Router) {
	r.Get("/environments/{uuid}/config/export", export.Environment)
	r.Get("/applications/{uuid}/config/export", export.Application)
}

func metricRoutes(r *api.Router) {
	r.Get("/servers/{uuid}/metrics", metrics.Server)
	r.Get("/applications/{uuid}/metrics", metrics.Application)
	r.Get("/databases/{uuid}/metrics", metrics.Database)
	r.Get("/applications/{uuid}/traffic", metrics.ApplicationTraffic)
	r.Get("/services/{uuid}/traffic", metrics.ServiceTraffic)
}

func projectRoutes(r *api.Router) {
	r.Core("/projects", projects.Index)
	r.Core("/projects/{uuid}", projects.Show)
	r.Core("/projects/{uuid}/environments", projects.Environments)
	r.Get("/projects/{uuid}/{environment_name_or_uuid}", projects.ShowEnvironment)

	r.ProjectUpdate("PATCH /projects/{uuid}", projects.Update)
	r.ProjectWrite("POST /projects", projects.Create)
	r.ProjectWrite("DELETE /projects/{uuid}", projects.Delete)
	r.ProjectWrite("POST /projects/{uuid}/environments", projects.CreateEnvironment)
	r.ProjectWrite("PATCH /projects/{uuid}/environments/{environment_name_or_uuid}", projects.UpdateEnvironment)
	r.ProjectWrite("DELETE /projects/{uuid}/environments/{environment_name_or_uuid}", projects.DeleteEnvironment)
}

func resourceRoutes(r *api.Router) {
	r.Get("/resources", resources.Index)

	r.Write("POST /applications/{uuid}/move", resources.Move("application"))
	r.Write("POST /applications/{uuid}/clone", resources.Clone("application"))
	r.Write("POST /applications/{uuid}/migrate", resources.Migrate("application"))
	r.Write("POST /databases/{uuid}/move", resources.Move("database"))
	r.Write("POST /databases/{uuid}/clone", resources.Clone("database"))
	r.Write("POST /databases/{uuid}/migrate", resources.Migrate("database"))
	r.Write("POST /services/{uuid}/move", resources.Move("service"))
	r.Write("POST /services/{uuid}/clone", resources.Clone("service"))
	r.Write("POST /services/{uuid}/migrate", resources.Migrate("service"))
}

func secretRoutes(r *api.Router) {
	r.Get("/applications/{uuid}/secret-manager", secrets.Application)
	r.Get("/services/{uuid}/secret-manager", secrets.Service)
	r.Get("/databases/{uuid}/secret-manager", secrets.Database)

	r.Write("PATCH /applications/{uuid}/secret-manager", secrets.SetSecretSource("application"))
	r.Write("DELETE /applications/{uuid}/secret-manager", secrets.RemoveSecretSource("application"))
	r.Write("GET /applications/{uuid}/secret-manager/keys", secrets.SecretKeys("application"))
	r.Write("POST /applications/{uuid}/secret-manager/references", secrets.AddSecretReference("application"))
	r.Write("POST /applications/{uuid}/secret-manager/import", secrets.ImportSecrets("application"))

	r.Write("PATCH /services/{uuid}/secret-manager", secrets.SetSecretSource("service"))
	r.Write("DELETE /services/{uuid}/secret-manager", secrets.RemoveSecretSource("service"))
	r.Write("GET /services/{uuid}/secret-manager/keys", secrets.SecretKeys("service"))
	r.Write("POST /services/{uuid}/secret-manager/references", secrets.AddSecretReference("service"))
	r.Write("POST /services/{uuid}/secret-manager/import", secrets.ImportSecrets("service"))

	r.Write("PATCH /databases/{uuid}/secret-manager", secrets.SetSecretSource("database"))
	r.Write("DELETE /databases/{uuid}/secret-manager", secrets.RemoveSecretSource("database"))
	r.Write("GET /databases/{uuid}/secret-manager/keys", secrets.SecretKeys("database"))
	r.Write("POST /databases/{uuid}/secret-manager/references", secrets.AddSecretReference("database"))
	r.Write("POST /databases/{uuid}/secret-manager/import", secrets.ImportSecrets("database"))
}

func serverRoutes(r *api.Router) {
	r.Core("/servers/{uuid}/resources", servers.Resources)
	r.Get("/servers", servers.Index)
	r.Get("/servers/{uuid}", servers.Show)
	r.Get("/servers/{uuid}/domains", servers.Domains)
	r.Get("/servers/{uuid}/docker-cleanup", servers.DockerCleanup)
	r.Get("/servers/{uuid}/docker-cleanup/executions", servers.DockerCleanupExecutions)
	r.Get("/servers/{uuid}/cloudflare-tunnel", servers.CloudflareTunnel)
	r.Get("/servers/{uuid}/sentinel", servers.Sentinel)
	r.Get("/servers/{uuid}/log-drains", servers.LogDrains)
	r.Get("/servers/{uuid}/image-scanning", servers.ImageScanning)
	r.Get("/servers/{uuid}/transfer", servers.Transfer)
	r.Get("/servers/{uuid}/proxy", servers.Proxy)

	r.Write("POST /servers", servers.Create)
	r.Write("PATCH /servers/{uuid}", servers.Update)
	r.Write("DELETE /servers/{uuid}", servers.Delete)
	r.Write("POST /servers/{uuid}/validate", servers.Validate)
	r.Write("POST /servers/{uuid}/previous-ip/restore", servers.RestorePreviousIP)
	r.Write("POST /servers/{uuid}/host-key/reset", servers.ResetHostKey)
	r.Write("GET /servers/import/check", servers.CheckImport)
	r.Write("POST /servers/import", servers.Import)
	r.Write("POST /servers/{uuid}/transfer/complete", servers.CompleteTransfer)
	r.Write("POST /servers/{uuid}/migrate", servers.Migrate)
	r.Terminal("POST /servers/{uuid}/exec", servers.Exec)
	// Sentinel signs in with its own token, so only the limit of the api group applies.
	r.Limited("POST /sentinel/push", servers.PushSentinel)
	r.Limited("POST /sentinel/control/assignment", nodes.Assignment)

	r.Write("PATCH /servers/{uuid}/docker-cleanup", servers.UpdateDockerCleanup)
	r.Write("POST /servers/{uuid}/docker-cleanup/run", servers.RunDockerCleanup)
	r.Write("PATCH /servers/{uuid}/image-scanning", servers.UpdateImageScanning)
	r.Write("PATCH /servers/{uuid}/log-drains", servers.UpdateLogDrains)
	r.Write("PATCH /servers/{uuid}/sentinel", servers.UpdateSentinel)
	r.Write("PATCH /servers/{uuid}/cloudflare-tunnel", servers.UpdateTunnel)
	r.Write("POST /servers/{uuid}/cloudflare-tunnel/enable", servers.SwitchTunnel(true))
	r.Write("POST /servers/{uuid}/cloudflare-tunnel/disable", servers.SwitchTunnel(false))
	r.Write("GET /servers/{uuid}/registries", servers.ListRegistries)
	r.Write("POST /servers/{uuid}/registries", servers.LoginRegistry)
	r.Write("DELETE /servers/{uuid}/registries/{registry}", servers.LogoutRegistry)
	r.Write("POST /servers/{uuid}/registries/{registry}/check", servers.CheckRegistry)
	r.Write("PATCH /servers/{uuid}/proxy", servers.UpdateProxy)
	r.Write("PUT /servers/{uuid}/proxy/configuration", servers.SaveProxyConfiguration)
	r.Write("POST /servers/{uuid}/proxy/restart", servers.RestartProxy)
}

func serviceRoutes(r *api.Router) {
	r.Get("/services", services.Index)
	r.Get("/services/{uuid}", services.Show)
	r.Get("/services/{uuid}/applications", services.Applications)
	r.Get("/services/{uuid}/applications/{app_uuid}", services.ShowApplication)
	r.Get("/services/{uuid}/databases", services.Databases)
	r.Get("/services/{uuid}/databases/{database_uuid}", services.ShowDatabase)
	r.Get("/services/{uuid}/storages", services.Storages)
	r.Get("/services/{uuid}/activities/{activity_id}", services.ShowActivity)
	r.Get("/services/{uuid}/databases/{database_uuid}/imports/{activity_id}", services.ImportStatus)

	r.Write("POST /services", services.Create)
	r.Write("PATCH /services/{uuid}", services.Update)
	r.Write("DELETE /services/{uuid}", services.Delete)
	r.Write("POST /services/{uuid}/start", services.Start)
	r.Write("POST /services/{uuid}/restart", services.Restart)
	r.Write("POST /services/{uuid}/stop", services.Stop)
	r.Write("GET /services/{uuid}/logs", services.Logs)

	r.Write("PATCH /services/{uuid}/applications/{app_uuid}", services.UpdateApplication)
	r.Write("GET /services/{uuid}/applications/{app_uuid}/logs", services.Application.Logs())
	r.Write("POST /services/{uuid}/applications/{app_uuid}/logs", services.Application.Logs())
	r.Write("POST /services/{uuid}/applications/{app_uuid}/start", services.Application.Start())
	r.Write("POST /services/{uuid}/applications/{app_uuid}/restart", services.Application.Restart())
	r.Write("POST /services/{uuid}/applications/{app_uuid}/stop", services.Application.Stop())

	r.Write("PATCH /services/{uuid}/databases/{database_uuid}", services.UpdateDatabase)
	r.Write("GET /services/{uuid}/databases/{database_uuid}/logs", services.Database.Logs())
	r.Write("POST /services/{uuid}/databases/{database_uuid}/start", services.Database.Start())
	r.Write("POST /services/{uuid}/databases/{database_uuid}/restart", services.Database.Restart())
	r.Write("POST /services/{uuid}/databases/{database_uuid}/stop", services.Database.Stop())
	r.Write("POST /services/{uuid}/databases/{database_uuid}/imports", services.Import)
	r.Write("POST /services/{uuid}/databases/{database_uuid}/imports/uploads", services.UploadImport)
}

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

func systemRoutes(r *api.Router) {
	r.Health("GET /api/health", system.Health)
	r.Health("GET /api/v1/health", system.Health)
	r.Core("/version", system.Version)

	// Former control URLs.
	r.Get("/disable", system.PostRequired)
	r.Get("/deploy", system.PostRequired)
	r.Get("/servers/{uuid}/validate", system.PostRequired)
	r.Get("/applications/{uuid}/start", system.PostRequired)
	r.Get("/applications/{uuid}/restart", system.PostRequired)
	r.Get("/applications/{uuid}/stop", system.PostRequired)
	r.Get("/databases/{uuid}/start", system.PostRequired)
	r.Get("/databases/{uuid}/restart", system.PostRequired)
	r.Get("/databases/{uuid}/stop", system.PostRequired)
	r.Get("/services/{uuid}/start", system.PostRequired)
	r.Get("/services/{uuid}/restart", system.PostRequired)
	r.Get("/services/{uuid}/stop", system.PostRequired)
	r.Get("/services/{uuid}/applications/{app_uuid}/start", system.PostRequired)
	r.Get("/services/{uuid}/applications/{app_uuid}/restart", system.PostRequired)
	r.Get("/services/{uuid}/applications/{app_uuid}/stop", system.PostRequired)

	r.Write("POST /disable", system.DisableAPI)
	r.Write("POST /mcp/enable", system.EnableMCP)
	r.Write("POST /mcp/disable", system.DisableMCP)
	r.Feedback("POST /api/feedback", system.Feedback(settings.Get().FeedbackWebhook))
}

func tagRoutes(r *api.Router) {
	r.Write("POST /tags", tags.Create)
	r.Write("PATCH /tags/{uuid}", tags.Update)
	r.Write("DELETE /tags/{uuid}", tags.Delete)

	r.Get("/applications/{uuid}/tags", tags.Application)
	r.Write("POST /applications/{uuid}/tags", tags.Attach("application"))
	r.Write("DELETE /applications/{uuid}/tags/{tag_uuid}", tags.Detach("application"))
	r.Get("/databases/{uuid}/tags", tags.Database)
	r.Write("POST /databases/{uuid}/tags", tags.Attach("database"))
	r.Write("DELETE /databases/{uuid}/tags/{tag_uuid}", tags.Detach("database"))
	r.Get("/services/{uuid}/tags", tags.Service)
	r.Write("POST /services/{uuid}/tags", tags.Attach("service"))
	r.Write("DELETE /services/{uuid}/tags/{tag_uuid}", tags.Detach("service"))
}

func taskRoutes(r *api.Router) {
	r.Get("/applications/{uuid}/scheduled-tasks", tasks.ApplicationTasks)
	r.Get("/applications/{uuid}/scheduled-tasks/{task_uuid}/executions", tasks.ApplicationExecutions)
	r.Write("POST /applications/{uuid}/scheduled-tasks", tasks.Create("application"))
	r.Write("PATCH /applications/{uuid}/scheduled-tasks/{task_uuid}", tasks.Update("application"))
	r.Write("DELETE /applications/{uuid}/scheduled-tasks/{task_uuid}", tasks.Delete("application"))
	r.Write("POST /applications/{uuid}/scheduled-tasks/{task_uuid}/execute", tasks.Execute("application"))

	r.Get("/services/{uuid}/scheduled-tasks", tasks.ServiceTasks)
	r.Get("/services/{uuid}/scheduled-tasks/{task_uuid}/executions", tasks.ServiceExecutions)
	r.Write("POST /services/{uuid}/scheduled-tasks", tasks.Create("service"))
	r.Write("PATCH /services/{uuid}/scheduled-tasks/{task_uuid}", tasks.Update("service"))
	r.Write("DELETE /services/{uuid}/scheduled-tasks/{task_uuid}", tasks.Delete("service"))
	r.Write("POST /services/{uuid}/scheduled-tasks/{task_uuid}/execute", tasks.Execute("service"))
}

func teamRoutes(r *api.Router) {
	r.Core("/tags", teams.Tags)
	r.Core("/teams", teams.Index)
	r.Core("/teams/current", teams.Current)
	r.Core("/team", teams.Current)
	r.Get("/teams/{id}", teams.Show)
	r.Get("/team/members", teams.CurrentMembers)
	r.Get("/teams/current/members", teams.CurrentMembers)
	r.Get("/teams/{id}/members", teams.Members)
	r.Write("PATCH /team", teams.UpdateTeam)

	r.Get("/notifications/discord", teams.ShowChannel("discord"))
	r.Get("/notifications/email", teams.ShowChannel("email"))
	r.Get("/notifications/gotify", teams.ShowChannel("gotify"))
	r.Get("/notifications/ntfy", teams.ShowChannel("ntfy"))
	r.Get("/notifications/pushover", teams.ShowChannel("pushover"))
	r.Get("/notifications/slack", teams.ShowChannel("slack"))
	r.Get("/notifications/telegram", teams.ShowChannel("telegram"))
	r.Get("/notifications/webhook", teams.ShowChannel("webhook"))
	r.Write("PATCH /notifications/discord", teams.UpdateChannel("discord"))
	r.Write("PATCH /notifications/email", teams.UpdateChannel("email"))
	r.Write("PATCH /notifications/gotify", teams.UpdateChannel("gotify"))
	r.Write("PATCH /notifications/ntfy", teams.UpdateChannel("ntfy"))
	r.Write("PATCH /notifications/pushover", teams.UpdateChannel("pushover"))
	r.Write("PATCH /notifications/slack", teams.UpdateChannel("slack"))
	r.Write("PATCH /notifications/telegram", teams.UpdateChannel("telegram"))
	r.Write("PATCH /notifications/webhook", teams.UpdateChannel("webhook"))
	r.Get("/settings/email", teams.ShowInstanceEmail)
	r.Write("PATCH /settings/email", teams.UpdateInstanceEmail)
}

func variableRoutes(r *api.Router) {
	r.Get("/team/envs", variables.Team)
	r.Get("/projects/{uuid}/envs", variables.Project)
	r.Get("/projects/{uuid}/environments/{environment_name_or_uuid}/envs", variables.Environment)
	r.Get("/servers/{uuid}/envs", variables.Server)
	r.Get("/applications/{uuid}/envs", variables.Application)
	r.Get("/databases/{uuid}/envs", variables.Database)
	r.Get("/services/{uuid}/envs", variables.Service)

	r.Write("POST /applications/{uuid}/envs", variables.Create("application"))
	r.Write("PATCH /applications/{uuid}/envs", variables.Update("application"))
	r.Write("PATCH /applications/{uuid}/envs/bulk", variables.Bulk("application"))
	r.Write("DELETE /applications/{uuid}/envs/{env_uuid}", variables.Delete("application"))

	r.Write("POST /databases/{uuid}/envs", variables.Create("database"))
	r.Write("PATCH /databases/{uuid}/envs", variables.Update("database"))
	r.Write("PATCH /databases/{uuid}/envs/bulk", variables.Bulk("database"))
	r.Write("DELETE /databases/{uuid}/envs/{env_uuid}", variables.Delete("database"))

	r.Write("POST /services/{uuid}/envs", variables.Create("service"))
	r.Write("PATCH /services/{uuid}/envs", variables.Update("service"))
	r.Write("PATCH /services/{uuid}/envs/bulk", variables.Bulk("service"))
	r.Write("DELETE /services/{uuid}/envs/{env_uuid}", variables.Delete("service"))

	r.Write("POST /team/envs", variables.CreateShared("team"))
	r.Write("PATCH /team/envs/{env_id}", variables.UpdateShared("team"))
	r.Write("DELETE /team/envs/{env_id}", variables.DeleteShared("team"))

	r.Write("POST /projects/{uuid}/envs", variables.CreateShared("project"))
	r.Write("PATCH /projects/{uuid}/envs/{env_id}", variables.UpdateShared("project"))
	r.Write("DELETE /projects/{uuid}/envs/{env_id}", variables.DeleteShared("project"))

	r.Write("POST /projects/{uuid}/environments/{environment_name_or_uuid}/envs", variables.CreateShared("environment"))
	r.Write("PATCH /projects/{uuid}/environments/{environment_name_or_uuid}/envs/{env_id}", variables.UpdateShared("environment"))
	r.Write("DELETE /projects/{uuid}/environments/{environment_name_or_uuid}/envs/{env_id}", variables.DeleteShared("environment"))

	r.Write("POST /servers/{uuid}/envs", variables.CreateShared("server"))
	r.Write("PATCH /servers/{uuid}/envs/{env_id}", variables.UpdateShared("server"))
	r.Write("DELETE /servers/{uuid}/envs/{env_id}", variables.DeleteShared("server"))
}

func vulnerabilityRoutes(r *api.Router) {
	r.Get("/vulnerabilities", vulnerabilities.Index)
	r.Get("/applications/{uuid}/vulnerabilities", vulnerabilities.Application)
	r.Get("/databases/{uuid}/vulnerabilities", vulnerabilities.Database)
	r.Get("/services/{uuid}/vulnerabilities", vulnerabilities.Service)
}

func workerRoutes(r *api.Router) {
	r.Instance("/workers", workers.Status)
	r.Instance("/workers/failed-jobs", workers.FailedJobs)
	r.Instance("/workers/failed-jobs/{uuid}", workers.FailedJob)
	r.Write("POST /workers/failed-jobs/{uuid}/retry", workers.RetryFailedJob)
	r.Write("DELETE /workers/failed-jobs/{uuid}", workers.DeleteFailedJob)
	r.Write("POST /workers/{host}/pause", workers.Pause)
	r.Write("POST /workers/{host}/continue", workers.Continue)
	r.Write("POST /workers/{host}/slots", workers.SetSlots)
}
