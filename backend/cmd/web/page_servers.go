package main

import (
	"app/handlers/web/serverresources"
	"app/handlers/web/servers"
	"app/internal/canvasview"
	"app/internal/webauth"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("server.index", func(c *webauth.Context) (*webauth.Response, error) {
			view, canvas := canvasview.ListView(c, "servers", "table")
			if canvas {
				return c.Redirect(c.Path("server.canvas.index")), nil
			}
			return servers.Index(c, view)
		})
		app.Handle("server.resources", serverresources.Index)
	})
}
