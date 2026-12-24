package main

import (
	"app/internal/apiwritestorages"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		for _, kind := range []string{"application", "database", "service"} {
			storages := "/api/v1/" + kind + "s/{uuid}/storages"
			a.handleWrite(routes, "POST "+storages, apiwritestorages.Create(kind))
			a.handleWrite(routes, "PATCH "+storages, apiwritestorages.Update(kind))
			a.handleWrite(routes, "DELETE "+storages+"/{storage_uuid}", apiwritestorages.Delete(kind))
			a.handleWrite(routes, "PUT "+storages+"/{storage_uuid}/backups", apiwritestorages.SetBackup(kind))
			a.handleWrite(routes, "DELETE "+storages+"/{storage_uuid}/backups", apiwritestorages.DeleteBackup(kind))
			a.handleWrite(routes, "POST "+storages+"/{storage_uuid}/backups/run", apiwritestorages.RunBackup(kind))
		}
	})
}
