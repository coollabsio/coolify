package routes

import (
	"app/handlers/api/variables"
	"app/internal/api"
)

func variableRoutes(r *api.Router) {
	envs := func(kind string) api.Handler {
		return func(c *api.Context) {
			variables.List(c.W, c.R, c.DB, c.P, kind, c.Effects, c.Cloud)
		}
	}
	r.Get("/team/envs", envs("team"))
	r.Get("/projects/{uuid}/envs", envs("project"))
	r.Get("/projects/{uuid}/environments/{environment_name_or_uuid}/envs", envs("environment"))
	r.Get("/servers/{uuid}/envs", envs("server"))
	r.Get("/applications/{uuid}/envs", envs("application"))
	r.Get("/databases/{uuid}/envs", envs("database"))
	r.Get("/services/{uuid}/envs", envs("service"))

	for _, kind := range []string{"application", "database", "service"} {
		envs := "/" + kind + "s/{uuid}/envs"
		r.Write("POST "+envs, variables.Create(kind))
		r.Write("PATCH "+envs, variables.Update(kind))
		r.Write("PATCH "+envs+"/bulk", variables.Bulk(kind))
		r.Write("DELETE "+envs+"/{env_uuid}", variables.Delete(kind))
	}
	for kind, path := range map[string]string{
		"team":        "/team",
		"project":     "/projects/{uuid}",
		"environment": "/projects/{uuid}/environments/{environment_name_or_uuid}",
		"server":      "/servers/{uuid}",
	} {
		r.Write("POST "+path+"/envs", variables.CreateShared(kind))
		r.Write("PATCH "+path+"/envs/{env_id}", variables.UpdateShared(kind))
		r.Write("DELETE "+path+"/envs/{env_id}", variables.DeleteShared(kind))
	}
}
