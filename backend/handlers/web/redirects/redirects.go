// Package redirects keeps old links working: the import opens on the page with the backups, and the settings of a backup are
// part of its page.
package redirects

import (
	"net/http"

	"app/internal/phpvalue"
	"app/internal/webauth"
)

// To sends an old link to the page with the given route name.
func To(route string) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		// Route::redirect() gives a location without the host.
		response, location := c.Redirect("/"), c.Path(route, routeParameters(c)...)
		response.Header.Set("Location", location)
		return response, nil
	}
}

// Permanent sends an old link to the page with the given route name, for good.
func Permanent(route string) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		response, err := To(route)(c)
		if err != nil {
			return nil, err
		}
		response.Status = http.StatusMovedPermanently
		response.Header.Set("Cache-Control", "private")
		return response, nil
	}
}

// DatabaseBackup sends the old page of a backup of a database to the page with all of them.
func DatabaseBackup(c *webauth.Context) (*webauth.Response, error) {
	return c.Redirect(c.Path("project.database.backup.index", routeParameters(c)...) + "?schedule=" + phpvalue.RawURLEncode(c.Params["backup_uuid"])), nil
}

// DashboardTab sends the old page of a tab of the dashboard to the tab. Its query string holds the filters.
func DashboardTab(tab string) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		target := "/dashboard/" + tab
		if query := c.QueryString(); query != "" {
			target += "?" + query
		}
		response := c.Redirect(target)
		// A browser can keep a permanent redirect, so PHP leaves out no-cache.
		response.Status = http.StatusMovedPermanently
		response.Header.Set("Cache-Control", "private")
		return response, nil
	}
}

// routeParameters are the names and values in the address of the request, for Context.Path.
func routeParameters(c *webauth.Context) (parameters []string) {
	for name, value := range c.Params {
		parameters = append(parameters, name, value)
	}
	return parameters
}
