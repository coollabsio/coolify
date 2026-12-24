package main

import (
	"app/internal/webauth"
	"app/internal/websettings"
)

func init() {
	pages = append(pages, func(app *webauth.App) {
		websettings.Register(app, websettings.Shell{Root: directories.root, LatestVersion: func(c *webauth.Context) (string, error) {
			settings, err := c.Settings()
			if err != nil {
				return "", err
			}
			return shell{directories}.latestVersion(c, settings)
		}})
	})
}
