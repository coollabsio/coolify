package webdata

import (
	"app/handlers/web/backups"
	"app/handlers/web/files"
	"app/handlers/web/redirects"
	"app/handlers/web/sbom"
	"app/handlers/web/variables"
	"app/handlers/web/volumes"
	"app/internal/live"
	"app/internal/webauth"
	"app/internal/webresource"
)

func init() {
	webresource.AddSection(variables.EnvironmentVariables)
	variables.RegisterEnvironmentVariables()
	variables.RegisterSecretManager()
	webresource.AddSection(volumes.PersistentStorage)
	volumes.RegisterPersistentStorage()
}

// Register adds the routes that are not a section of the resource pages.
func Register(app *webauth.App, jobs func(*webauth.Context) *live.Deps) {
	files.RegisterFiles(app)
	backups.RegisterDownloads(app)
	sbom.RegisterSBOM(app)
	backups.RegisterDatabaseBackups(app, jobs)
	backups.RegisterDatabaseImport(app)
	redirects.RegisterRedirects(app)
	backups.RegisterVolumeBackups(app, jobs)
}
