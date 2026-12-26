package routes

import (
	"app/handlers/api/deployments"
	"app/internal/api"
)

func deploymentRoutes(r *api.Router) {
	r.Get("/deployments", deployments.Index)
	r.Get("/deployments/{uuid}", deployments.Show)
	r.Get("/deployments/applications/{uuid}", deployments.History)
	r.Write("POST /deploy", deployments.Deploy)
	r.Write("POST /deployments/{uuid}/cancel", deployments.Cancel)
}
