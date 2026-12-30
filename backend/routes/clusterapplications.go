package routes

import (
	"app/handlers/api/clusterapplications"
	"app/handlers/api/nodes"
	"app/internal/api"
)

// clusterApplicationRoutes read through a unit, because the status of an application needs one.
func clusterApplicationRoutes(r *api.Router) {
	r.Write("GET /cluster-applications", nodes.InUse(clusterapplications.Index))
	r.Write("GET /cluster-applications/{uuid}", nodes.InUse(clusterapplications.Show))
	r.Write("PATCH /cluster-applications/{uuid}/domains", nodes.InUse(clusterapplications.Domains))
	r.Write("GET /cluster-applications/{uuid}/logs", nodes.InUse(clusterapplications.Logs))
	r.Write("POST /cluster-applications/docker-image", nodes.Enabled(clusterapplications.CreateDockerImage))
	r.Write("POST /cluster-applications/{uuid}/deploy", nodes.InUse(clusterapplications.Deploy))
	r.Write("POST /cluster-applications/{uuid}/start", nodes.InUse(clusterapplications.Deploy))
	r.Write("POST /cluster-applications/{uuid}/stop", nodes.InUse(clusterapplications.Stop))
	r.Write("POST /cluster-applications/{uuid}/restart", nodes.InUse(clusterapplications.Restart))
	r.Write("DELETE /cluster-applications/{uuid}", nodes.InUse(clusterapplications.Delete))
}
