package routes

import (
	"app/handlers/api/audit"
	"app/internal/api"
)

func auditRoutes(r *api.Router) {
	r.Get("/audit-events", func(c *api.Context) {
		audit.List(c.W, c.R, c.DB, c.P)
	})
}
