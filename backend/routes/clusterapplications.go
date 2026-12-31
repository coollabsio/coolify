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
	r.Write("POST /cluster-applications/dockerfile", nodes.Enabled(clusterapplications.CreateDockerfile))
	r.Write("POST /cluster-applications/public", nodes.Enabled(clusterapplications.CreatePublic))
	r.Write("POST /cluster-applications/private-github-app", nodes.Enabled(clusterapplications.CreatePrivateGithubApp))
	r.Write("POST /cluster-applications/private-gitlab-app", nodes.Enabled(clusterapplications.CreatePrivateGitlabApp))
	r.Write("POST /cluster-applications/private-gitea-app", nodes.Enabled(clusterapplications.CreatePrivateGiteaApp))
	r.Write("POST /cluster-applications/private-deploy-key", nodes.Enabled(clusterapplications.CreatePrivateDeployKey))
	r.Write("POST /cluster-applications/{uuid}/deploy", nodes.InUse(clusterapplications.Deploy))
	r.Write("POST /cluster-applications/{uuid}/start", nodes.InUse(clusterapplications.Deploy))
	r.Write("POST /cluster-applications/{uuid}/stop", nodes.InUse(clusterapplications.Stop))
	r.Write("POST /cluster-applications/{uuid}/restart", nodes.InUse(clusterapplications.Restart))
	r.Write("GET /cluster-applications/{uuid}/deployments", nodes.InUse(clusterapplications.Deployments))
	r.Write("GET /cluster-applications/{uuid}/builds", nodes.InUse(clusterapplications.Builds))
	r.Write("GET /cluster-applications/{uuid}/builds/{build_uuid}", nodes.InUse(clusterapplications.Build))
	r.Write("GET /cluster-applications/{uuid}/revisions", nodes.InUse(clusterapplications.Revisions))
	r.Write("POST /cluster-applications/{uuid}/rollback", nodes.InUse(clusterapplications.Rollback))
	r.Write("DELETE /cluster-applications/{uuid}", nodes.InUse(clusterapplications.Delete))
}
