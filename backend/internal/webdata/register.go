package webdata

import (
	"database/sql"
	"errors"

	"app/internal/live"
	"app/internal/webauth"
	"app/internal/webresource"
)

func init() {
	webresource.AddSection(EnvironmentVariables)
	RegisterEnvironmentVariables()
	RegisterSecretManager()
	webresource.AddSection(PersistentStorage)
	registerPersistentStorage()
}

func noRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// Register adds the routes that are not a section of the resource pages.
func Register(app *webauth.App, jobs func(*webauth.Context) *live.Deps) {
	registerFiles(app)
	registerDownloads(app)
	registerSBOM(app)
	registerDatabaseBackups(app, jobs)
	registerDatabaseImport(app)
	registerRedirects(app)
	registerVolumeBackups(app, jobs)
}
