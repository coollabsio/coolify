package routes

import (
	"app/handlers/api/nodes"
	"app/internal/api"
)

// nodeRoutes are the servers of a cluster.
func nodeRoutes(r *api.Router) {
	r.Write("GET /nodes", nodes.InUse(nodes.Index))
	r.Write("GET /nodes/{uuid}", nodes.InUse(nodes.Show))
	r.Write("PATCH /nodes/{uuid}/roles", nodes.InUse(nodes.Roles))
	r.Write("PATCH /nodes/{uuid}/builds", nodes.InUse(nodes.Builds))
	r.Write("POST /nodes/{uuid}/image-cleanup", nodes.InUse(nodes.CleanupImages))
	r.Write("POST /nodes/{uuid}/sentinel/upgrade", nodes.InUse(nodes.UpgradeSentinel))
	r.Write("DELETE /nodes/{uuid}", nodes.InUse(nodes.DeleteNode))
}
