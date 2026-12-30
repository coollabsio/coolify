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
	app.Handle("project.cluster-application.logs", clusterapps.Show)
	app.Handle("project.cluster-application.danger", clusterapps.Show)
	app.Handle("project.cluster-application.danger.delete", clusterapps.Delete)
	app.Handle("project.cluster-application.danger.delete-from-coolify-only", clusterapps.DeleteFromCoolifyOnly)
	app.Handle("project.cluster-application.general.details", clusterapps.SaveDetails)
	app.Handle("project.cluster-application.general.configuration", clusterapps.SaveConfiguration)
	app.Handle("project.cluster-application.domains", clusterapps.Show)
	app.Handle("project.cluster-application.domains.add", clusterapps.AddDomain)
	app.Handle("project.cluster-application.domains.update", clusterapps.UpdateDomain)
	app.Handle("project.cluster-application.domains.remove", clusterapps.RemoveDomain)
	app.Handle("project.cluster-application.domains.generate", clusterapps.GenerateDomain)
	app.Handle("project.cluster-application.domains.redirects", clusterapps.SaveRedirects)
	app.Handle("project.cluster-application.domains.internal-dns-name", clusterapps.SaveInternalDNSName)
	app.Handle("project.cluster-application.domains.options", clusterapps.SaveOptions)
	app.Handle("project.cluster-application.domains.options.password", clusterapps.GenerateBasicAuthPassword)
	app.HandleSlow("resource.cluster-logs.read", clusterapps.ReadLogs)
	app.HandleSlow("resource.cluster-logs.copy", clusterapps.CopyLogs)
	app.HandleSlow("resource.cluster-logs.download", clusterapps.DownloadLogs)
}
