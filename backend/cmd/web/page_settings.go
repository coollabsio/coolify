package main

import (
	"app/internal/webauth"
	"app/internal/websettings"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		websettings.Register(app, websettings.Shell{Root: webshell.Directories.Root, LatestVersion: func(c *webauth.Context) (string, error) {
			settings, err := c.Settings()
			if err != nil {
				return "", err
			}
			return webshell.Shell{Files: webshell.Directories}.LatestVersion(c, settings)
		}})
	})
}
