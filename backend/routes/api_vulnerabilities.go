package routes

import (
	"app/handlers/api/vulnerabilities"
	"app/internal/api"
)

func vulnerabilityRoutes(r *api.Router) {
	r.Get("/vulnerabilities", vulnerabilities.Index)
	r.Get("/applications/{uuid}/vulnerabilities", vulnerabilities.Application)
	r.Get("/databases/{uuid}/vulnerabilities", vulnerabilities.Database)
	r.Get("/services/{uuid}/vulnerabilities", vulnerabilities.Service)
}
