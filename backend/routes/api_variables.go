package routes

import (
	"app/handlers/api/variables"
	"app/internal/api"
)

func variableRoutes(r *api.Router) {
	r.Get("/team/envs", variables.Team)
	r.Get("/projects/{uuid}/envs", variables.Project)
	r.Get("/projects/{uuid}/environments/{environment_name_or_uuid}/envs", variables.Environment)
	r.Get("/servers/{uuid}/envs", variables.Server)
	r.Get("/applications/{uuid}/envs", variables.Application)
	r.Get("/databases/{uuid}/envs", variables.Database)
	r.Get("/services/{uuid}/envs", variables.Service)

	r.Write("POST /applications/{uuid}/envs", variables.Create("application"))
	r.Write("PATCH /applications/{uuid}/envs", variables.Update("application"))
	r.Write("PATCH /applications/{uuid}/envs/bulk", variables.Bulk("application"))
	r.Write("DELETE /applications/{uuid}/envs/{env_uuid}", variables.Delete("application"))

	r.Write("POST /databases/{uuid}/envs", variables.Create("database"))
	r.Write("PATCH /databases/{uuid}/envs", variables.Update("database"))
	r.Write("PATCH /databases/{uuid}/envs/bulk", variables.Bulk("database"))
	r.Write("DELETE /databases/{uuid}/envs/{env_uuid}", variables.Delete("database"))

	r.Write("POST /services/{uuid}/envs", variables.Create("service"))
	r.Write("PATCH /services/{uuid}/envs", variables.Update("service"))
	r.Write("PATCH /services/{uuid}/envs/bulk", variables.Bulk("service"))
	r.Write("DELETE /services/{uuid}/envs/{env_uuid}", variables.Delete("service"))

	r.Write("POST /team/envs", variables.CreateShared("team"))
	r.Write("PATCH /team/envs/{env_id}", variables.UpdateShared("team"))
	r.Write("DELETE /team/envs/{env_id}", variables.DeleteShared("team"))

	r.Write("POST /projects/{uuid}/envs", variables.CreateShared("project"))
	r.Write("PATCH /projects/{uuid}/envs/{env_id}", variables.UpdateShared("project"))
	r.Write("DELETE /projects/{uuid}/envs/{env_id}", variables.DeleteShared("project"))

	r.Write("POST /projects/{uuid}/environments/{environment_name_or_uuid}/envs", variables.CreateShared("environment"))
	r.Write("PATCH /projects/{uuid}/environments/{environment_name_or_uuid}/envs/{env_id}", variables.UpdateShared("environment"))
	r.Write("DELETE /projects/{uuid}/environments/{environment_name_or_uuid}/envs/{env_id}", variables.DeleteShared("environment"))

	r.Write("POST /servers/{uuid}/envs", variables.CreateShared("server"))
	r.Write("PATCH /servers/{uuid}/envs/{env_id}", variables.UpdateShared("server"))
	r.Write("DELETE /servers/{uuid}/envs/{env_id}", variables.DeleteShared("server"))
}
