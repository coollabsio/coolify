package main

import (
	"app/internal/apiwritetags"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		a.handleWrite(routes, "POST /api/v1/tags", apiwritetags.Create)
		a.handleWrite(routes, "PATCH /api/v1/tags/{uuid}", apiwritetags.Update)
		a.handleWrite(routes, "DELETE /api/v1/tags/{uuid}", apiwritetags.Delete)
		for _, kind := range []string{"application", "database", "service"} {
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/tags", apiwritetags.Attach(kind))
			a.handleWrite(routes, "DELETE /api/v1/"+kind+"s/{uuid}/tags/{tag_uuid}", apiwritetags.Detach(kind))
		}
	})
}
