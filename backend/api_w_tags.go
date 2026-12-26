package main

import (
	"app/handlers/api/tags"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		a.handleWrite(routes, "POST /api/v1/tags", tags.Create)
		a.handleWrite(routes, "PATCH /api/v1/tags/{uuid}", tags.Update)
		a.handleWrite(routes, "DELETE /api/v1/tags/{uuid}", tags.Delete)
		for _, kind := range []string{"application", "database", "service"} {
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/tags", tags.Attach(kind))
			a.handleWrite(routes, "DELETE /api/v1/"+kind+"s/{uuid}/tags/{tag_uuid}", tags.Detach(kind))
		}
	})
}
