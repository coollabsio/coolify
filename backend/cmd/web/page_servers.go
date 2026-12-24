package main

import (
	"app/internal/webauth"
	"app/internal/webservers"
)

func init() {
	pages = append(pages, func(app *webauth.App) {
		app.Handle("server.index", func(c *webauth.Context) (*webauth.Response, error) {
			view, canvas := listView(c, "servers", "table")
			if canvas {
				return c.Redirect(c.Path("server.canvas.index")), nil
			}
			return webservers.Index(c, view)
		})
		app.Handle("server.address", webservers.Address)
		app.Handle("server.dashboard-metrics", webservers.DashboardMetrics)
		app.Handle("server.metrics.data", webservers.MetricsData)
		app.Handle("server.layout.status", webservers.LayoutStatus)
		app.Handle("server.resources", serverResources)
		app.Handle("server.swarm", webservers.Swarm)
		app.Handle("server.advanced", webservers.Advanced)
		app.Handle("server.private-key", webservers.PrivateKey)
		app.Handle("server.cloud-provider-token", webservers.CloudToken)
		app.Handle("server.log-drains", webservers.LogDrains)
		app.Handle("server.metrics", webservers.Metrics)
	})
}
