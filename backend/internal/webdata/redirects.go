package webdata

import "app/internal/webauth"

// registerRedirects keeps old links to the import working: it opens on the page with the backups.
func registerRedirects(app *webauth.App) {
	for from, to := range map[string]string{
		"project.database.import-backup":         databaseBackupsPage,
		"project.service.import-backup":          "project.service.volume-backups.index",
		"project.service.import-backup.database": "project.service.database.backups",
		"project.service.database.import":        "project.service.database.backups",
	} {
		app.Handle(from, func(c *webauth.Context) (*webauth.Response, error) {
			parameters := []string{}
			for _, name := range []string{"project_uuid", "environment_uuid", "database_uuid", "service_uuid", "stack_service_uuid"} {
				if value, ok := c.Params[name]; ok {
					parameters = append(parameters, name, value)
				}
			}
			// Route::redirect() gives a location without the host.
			response, location := c.Redirect("/"), c.Path(to, parameters...)
			response.Header.Set("Location", location)
			return response, nil
		})
	}
}
