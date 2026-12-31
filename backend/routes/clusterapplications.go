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
	r.Write("PATCH /cluster-applications/{uuid}", nodes.InUse(clusterapplications.Update))
	r.Write("PATCH /cluster-applications/{uuid}/domains", nodes.InUse(clusterapplications.Domains))
	r.Write("PATCH /cluster-applications/{uuid}/resources", nodes.InUse(clusterapplications.Resources))
	r.Write("GET /cluster-applications/{uuid}/ports", nodes.InUse(clusterapplications.Ports))
	r.Write("POST /cluster-applications/{uuid}/ports", nodes.InUse(clusterapplications.PublishPort))
	r.Write("DELETE /cluster-applications/{uuid}/ports/{port_uuid}", nodes.InUse(clusterapplications.RemovePort))
	r.Write("GET /cluster-applications/{uuid}/envs", nodes.InUse(clusterapplications.Envs))
	r.Write("POST /cluster-applications/{uuid}/envs", nodes.InUse(clusterapplications.CreateEnv))
	r.Write("PATCH /cluster-applications/{uuid}/envs", nodes.InUse(clusterapplications.UpdateEnv))
	r.Write("PATCH /cluster-applications/{uuid}/envs/bulk", nodes.InUse(clusterapplications.BulkEnvs))
	r.Write("DELETE /cluster-applications/{uuid}/envs/{env_uuid}", nodes.InUse(clusterapplications.DeleteEnv))
	r.Write("GET /cluster-applications/{uuid}/files", nodes.InUse(clusterapplications.Files))
	r.Write("PATCH /cluster-applications/{uuid}/files", nodes.InUse(clusterapplications.UpdateFiles))
	r.Write("GET /cluster-applications/{uuid}/volumes", nodes.InUse(clusterapplications.Volumes))
	r.Write("POST /cluster-applications/{uuid}/volumes", nodes.Enabled(clusterapplications.CreateVolume))
	r.Write("PATCH /cluster-applications/{uuid}/volumes/{volume_uuid}", nodes.InUse(clusterapplications.UpdateVolume))
	r.Write("DELETE /cluster-applications/{uuid}/volumes/{volume_uuid}", nodes.InUse(clusterapplications.DeleteVolume))
	r.Write("GET /cluster-applications/{uuid}/logs", nodes.InUse(clusterapplications.Logs))
	r.Write("POST /cluster-applications/docker-image", nodes.Enabled(clusterapplications.CreateDockerImage))
	r.Write("POST /cluster-applications/{uuid}/deploy", nodes.InUse(clusterapplications.Deploy))
	r.Write("POST /cluster-applications/{uuid}/start", nodes.InUse(clusterapplications.Deploy))
	r.Write("POST /cluster-applications/{uuid}/stop", nodes.InUse(clusterapplications.Stop))
	r.Write("POST /cluster-applications/{uuid}/restart", nodes.InUse(clusterapplications.Restart))
	r.Write("DELETE /cluster-applications/{uuid}", nodes.InUse(clusterapplications.Delete))
}
