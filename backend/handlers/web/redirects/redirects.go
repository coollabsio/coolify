package redirects

import (
	"net/http"

	"app/handlers/web/backups"
	"app/internal/webauth"
)

const applicationPath, servicePath = "GET project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}", "GET project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}"

// RegisterRedirects keeps old links working: the import opens on the page with the backups, and the settings of a backup are
// part of its page.
func RegisterRedirects(app *webauth.App) {
	for from, to := range map[string]string{
		"project.database.import-backup":         backups.DatabaseBackupsPage,
		"project.service.import-backup":          "project.service.volume-backups.index",
		"project.service.import-backup.database": "project.service.database.backups",
		"project.service.database.import":        "project.service.database.backups",

		applicationPath + "/backups/{backup_uuid}/s3":                         "project.application.backup.show",
		applicationPath + "/backups/{backup_uuid}/retention":                  "project.application.backup.show",
		applicationPath + "/servers":                                          "project.application.scaling",
		servicePath + "/storage-backups/{backup_uuid}/s3":                     "project.service.volume-backups.show",
		servicePath + "/storage-backups/{backup_uuid}/retention":              "project.service.volume-backups.show",
		servicePath + "/{stack_service_uuid}/backups/{backup_uuid}/s3":        "project.service.database.backup.show",
		servicePath + "/{stack_service_uuid}/backups/{backup_uuid}/retention": "project.service.database.backup.show",
	} {
		app.Handle(from, func(c *webauth.Context) (*webauth.Response, error) {
			// Route::redirect() gives a location without the host.
			response, location := c.Redirect("/"), c.Path(to, routeParameters(c)...)
			response.Header.Set("Location", location)
			return response, nil
		})
	}
	app.Handle("GET project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}/backups/{backup_uuid}/{section?}", func(c *webauth.Context) (*webauth.Response, error) {
		return c.Redirect(c.Path(backups.DatabaseBackupsPage, routeParameters(c)...) + "?schedule=" + webauth.RawEncode(c.Params["backup_uuid"])), nil
	})
	// The tabs of the dashboard were pages before. Their query string holds the filters.
	for _, tab := range []string{"security", "vulnerabilities", "backups"} {
		app.Handle("GET "+tab, func(c *webauth.Context) (*webauth.Response, error) {
			target := "/dashboard/" + tab
			if query := c.QueryString(); query != "" {
				target += "?" + query
			}
			response := c.Redirect(target)
			// A browser can keep a permanent redirect, so PHP leaves out no-cache.
			response.Status = http.StatusMovedPermanently
			response.Header.Set("Cache-Control", "private")
			return response, nil
		})
	}
}

// routeParameters are the names and values in the address of the request, for Context.Path.
func routeParameters(c *webauth.Context) (parameters []string) {
	for name, value := range c.Params {
		parameters = append(parameters, name, value)
	}
	return parameters
}
