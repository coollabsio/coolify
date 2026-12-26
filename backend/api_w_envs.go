package main

import (
	"app/handlers/api/variables"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		for _, kind := range []string{"application", "database", "service"} {
			envs := "/api/v1/" + kind + "s/{uuid}/envs"
			a.handleWrite(routes, "POST "+envs, variables.Create(kind))
			a.handleWrite(routes, "PATCH "+envs, variables.Update(kind))
			a.handleWrite(routes, "PATCH "+envs+"/bulk", variables.Bulk(kind))
			a.handleWrite(routes, "DELETE "+envs+"/{env_uuid}", variables.Delete(kind))
		}
		for kind, path := range map[string]string{
			"team":        "/api/v1/team",
			"project":     "/api/v1/projects/{uuid}",
			"environment": "/api/v1/projects/{uuid}/environments/{environment_name_or_uuid}",
			"server":      "/api/v1/servers/{uuid}",
		} {
			a.handleWrite(routes, "POST "+path+"/envs", variables.CreateShared(kind))
			a.handleWrite(routes, "PATCH "+path+"/envs/{env_id}", variables.UpdateShared(kind))
			a.handleWrite(routes, "DELETE "+path+"/envs/{env_id}", variables.DeleteShared(kind))
		}
	})
}
