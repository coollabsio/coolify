package main

import (
	"app/internal/apiwriteapps"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		a.handleWrite(routes, "DELETE /api/v1/applications/{uuid}", apiwriteapps.Delete)
	})
}
