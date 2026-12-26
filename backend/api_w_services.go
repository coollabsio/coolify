package main

import (
	"app/handlers/api/services"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		const service = "/api/v1/services/{uuid}"
		a.handleWrite(routes, "POST /api/v1/services", services.Create)
		a.handleWrite(routes, "PATCH "+service, services.Update)
		a.handleWrite(routes, "DELETE "+service, services.Delete)
		a.handleWrite(routes, "POST "+service+"/start", services.Start)
		a.handleWrite(routes, "POST "+service+"/restart", services.Restart)
		a.handleWrite(routes, "POST "+service+"/stop", services.Stop)
		a.handleWrite(routes, "GET "+service+"/logs", services.Logs)

		const application = service + "/applications/{app_uuid}"
		a.handleWrite(routes, "PATCH "+application, services.UpdateApplication)
		a.handleWrite(routes, "GET "+application+"/logs", services.Application.Logs())
		a.handleWrite(routes, "POST "+application+"/logs", services.Application.Logs())
		a.handleWrite(routes, "POST "+application+"/start", services.Application.Start())
		a.handleWrite(routes, "POST "+application+"/restart", services.Application.Restart())
		a.handleWrite(routes, "POST "+application+"/stop", services.Application.Stop())

		const database = service + "/databases/{database_uuid}"
		a.handleWrite(routes, "PATCH "+database, services.UpdateDatabase)
		a.handleWrite(routes, "GET "+database+"/logs", services.Database.Logs())
		a.handleWrite(routes, "POST "+database+"/start", services.Database.Start())
		a.handleWrite(routes, "POST "+database+"/restart", services.Database.Restart())
		a.handleWrite(routes, "POST "+database+"/stop", services.Database.Stop())
		a.handleWrite(routes, "POST "+database+"/imports", services.Import)
		a.handleWrite(routes, "POST "+database+"/imports/uploads", services.UploadImport)
	})
}
