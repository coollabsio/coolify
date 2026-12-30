package routes

import (
	"app/handlers/api/nodes"
	"app/internal/api"
)

// clusterRoutes read through a unit, because the status of an application needs one.
func clusterRoutes(r *api.Router) {
	r.Write("GET /clusters", nodes.InUse(nodes.Clusters))
	r.Write("GET /clusters/{uuid}", nodes.InUse(nodes.ShowCluster))
}
