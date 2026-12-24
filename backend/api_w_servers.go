package main

import (
	"app/internal/apiwriteservers"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		a.handleWrite(routes, "POST /api/v1/servers", apiwriteservers.Create)
		a.handleWrite(routes, "PATCH /api/v1/servers/{uuid}", apiwriteservers.Update)
		a.handleWrite(routes, "DELETE /api/v1/servers/{uuid}", apiwriteservers.Delete)
		a.handleWrite(routes, "POST /api/v1/servers/{uuid}/validate", apiwriteservers.Validate)
		a.handleWrite(routes, "POST /api/v1/servers/{uuid}/host-key/reset", apiwriteservers.ResetHostKey)
		a.handleTerminal(routes, "POST /api/v1/servers/{uuid}/exec", apiwriteservers.Exec)
		a.handleWrite(routes, "POST /api/v1/servers/{server_uuid}/destinations", apiwriteservers.CreateDestination)
		a.handleWrite(routes, "PATCH /api/v1/destinations/{uuid}", apiwriteservers.UpdateDestination)
		a.handleWrite(routes, "DELETE /api/v1/destinations/{uuid}", apiwriteservers.DeleteDestination)
	})
}
