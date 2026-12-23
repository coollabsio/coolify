package main

import (
	"app/internal/apiwriteenvs"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		for _, kind := range []string{"application", "database", "service"} {
			envs := "/api/v1/" + kind + "s/{uuid}/envs"
			a.handleWrite(routes, "POST "+envs, apiwriteenvs.Create(kind))
			a.handleWrite(routes, "PATCH "+envs, apiwriteenvs.Update(kind))
			a.handleWrite(routes, "PATCH "+envs+"/bulk", apiwriteenvs.Bulk(kind))
			a.handleWrite(routes, "DELETE "+envs+"/{env_uuid}", apiwriteenvs.Delete(kind))
		}
		for kind, path := range map[string]string{
			"team":        "/api/v1/team",
			"project":     "/api/v1/projects/{uuid}",
			"environment": "/api/v1/projects/{uuid}/environments/{environment_name_or_uuid}",
			"server":      "/api/v1/servers/{uuid}",
		} {
			a.handleWrite(routes, "POST "+path+"/envs", apiwriteenvs.CreateShared(kind))
			a.handleWrite(routes, "PATCH "+path+"/envs/{env_id}", apiwriteenvs.UpdateShared(kind))
			a.handleWrite(routes, "DELETE "+path+"/envs/{env_id}", apiwriteenvs.DeleteShared(kind))
		}
	})
}
