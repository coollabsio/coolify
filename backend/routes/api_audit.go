package routes

import (
	"app/handlers/api/audit"
	"app/internal/api"
)

func auditRoutes(r *api.Router) {
	r.Get("/audit-events", audit.Index)
}
