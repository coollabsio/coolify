package routes

import (
	"app/handlers/api/deployments"
	"app/internal/api"
)

func deploymentRoutes(r *api.Router) {
	r.Get("/deployments", func(c *api.Context) {
		deployments.Active(c.W, c.R, c.DB, c.P)
	})
	r.Get("/deployments/{uuid}", func(c *api.Context) {
		deployments.Detail(c.W, c.R, c.DB, c.P)
	})
	r.Get("/deployments/applications/{uuid}", func(c *api.Context) {
		deployments.History(c.W, c.R, c.DB, c.P)
	})
	r.Write("POST /deploy", deployments.Deploy)
	r.Write("POST /deployments/{uuid}/cancel", deployments.Cancel)
}
