package routes

import (
	"app/handlers/api/metrics"
	"app/internal/api"
)

func metricRoutes(r *api.Router) {
	r.Get("/servers/{uuid}/metrics", metrics.Server)
	r.Get("/applications/{uuid}/metrics", metrics.Application)
	r.Get("/databases/{uuid}/metrics", metrics.Database)
	r.Get("/applications/{uuid}/traffic", metrics.ApplicationTraffic)
	r.Get("/services/{uuid}/traffic", metrics.ServiceTraffic)
}
