package routes

import (
	"app/handlers/api/vulnerabilities"
	"app/internal/api"
)

func vulnerabilityRoutes(r *api.Router) {
	h := vulnerabilities.Handler{DB: r.DB}
	r.Get("/vulnerabilities", adapt(h.List))
	r.Get("/applications/{uuid}/vulnerabilities", adapt(h.Application))
	r.Get("/databases/{uuid}/vulnerabilities", adapt(h.Database))
	r.Get("/services/{uuid}/vulnerabilities", adapt(h.Service))
}
