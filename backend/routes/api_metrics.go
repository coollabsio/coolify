package routes

import (
	"app/handlers/api/metrics"
	"app/internal/api"
)

func metricRoutes(r *api.Router) {
	read := func(kind string, traffic bool) api.Handler {
		return func(c *api.Context) {
			metrics.Serve(c.W, c.R, c.DB, c.P, kind, traffic)
		}
	}
	r.Get("/servers/{uuid}/metrics", read("Server", false))
	r.Get("/applications/{uuid}/metrics", read("Application", false))
	r.Get("/databases/{uuid}/metrics", read("Database", false))
	r.Get("/applications/{uuid}/traffic", read("Application", true))
	r.Get("/services/{uuid}/traffic", read("Service", true))
}
