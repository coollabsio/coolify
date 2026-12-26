package main

import (
	apistorages "app/handlers/api/storages"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		for _, kind := range []string{"application", "database", "service"} {
			storages := "/api/v1/" + kind + "s/{uuid}/storages"
			a.handleWrite(routes, "POST "+storages, apistorages.Create(kind))
			a.handleWrite(routes, "PATCH "+storages, apistorages.Update(kind))
			a.handleWrite(routes, "DELETE "+storages+"/{storage_uuid}", apistorages.Delete(kind))
			a.handleWrite(routes, "PUT "+storages+"/{storage_uuid}/backups", apistorages.SetBackup(kind))
			a.handleWrite(routes, "DELETE "+storages+"/{storage_uuid}/backups", apistorages.DeleteBackup(kind))
			a.handleWrite(routes, "POST "+storages+"/{storage_uuid}/backups/run", apistorages.RunBackup(kind))
		}
	})
}
