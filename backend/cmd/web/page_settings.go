package main

import (
	"app/handlers/web/settings"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		settings.Register(app, settings.Shell{Root: webshell.Directories.Root, LatestVersion: func(c *webauth.Context) (string, error) {
			settings, err := c.Settings()
			if err != nil {
				return "", err
			}
			return webshell.Shell{Files: webshell.Directories}.LatestVersion(c, settings)
		}})
	})
}
