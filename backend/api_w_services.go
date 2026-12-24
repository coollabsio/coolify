package main

import (
	"app/internal/apiwriteservices"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		const service = "/api/v1/services/{uuid}"
		a.handleWrite(routes, "POST /api/v1/services", apiwriteservices.Create)
		a.handleWrite(routes, "PATCH "+service, apiwriteservices.Update)
		a.handleWrite(routes, "DELETE "+service, apiwriteservices.Delete)
		a.handleWrite(routes, "POST "+service+"/start", apiwriteservices.Start)
		a.handleWrite(routes, "POST "+service+"/restart", apiwriteservices.Restart)
		a.handleWrite(routes, "POST "+service+"/stop", apiwriteservices.Stop)
		a.handleWrite(routes, "GET "+service+"/logs", apiwriteservices.Logs)

		const application = service + "/applications/{app_uuid}"
		a.handleWrite(routes, "PATCH "+application, apiwriteservices.UpdateApplication)
		a.handleWrite(routes, "GET "+application+"/logs", apiwriteservices.Application.Logs())
		a.handleWrite(routes, "POST "+application+"/logs", apiwriteservices.Application.Logs())
		a.handleWrite(routes, "POST "+application+"/start", apiwriteservices.Application.Start())
		a.handleWrite(routes, "POST "+application+"/restart", apiwriteservices.Application.Restart())
		a.handleWrite(routes, "POST "+application+"/stop", apiwriteservices.Application.Stop())

		const database = service + "/databases/{database_uuid}"
		a.handleWrite(routes, "PATCH "+database, apiwriteservices.UpdateDatabase)
		a.handleWrite(routes, "GET "+database+"/logs", apiwriteservices.Database.Logs())
		a.handleWrite(routes, "POST "+database+"/start", apiwriteservices.Database.Start())
		a.handleWrite(routes, "POST "+database+"/restart", apiwriteservices.Database.Restart())
		a.handleWrite(routes, "POST "+database+"/stop", apiwriteservices.Database.Stop())
		a.handleWrite(routes, "POST "+database+"/imports", apiwriteservices.Import)
		a.handleWrite(routes, "POST "+database+"/imports/uploads", apiwriteservices.UploadImport)
	})
}
