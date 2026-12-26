package routes

import (
	"app/handlers/api/services"
	"app/internal/api"
)

func serviceRoutes(r *api.Router) {
	handle := func(endpoint string) api.Handler {
		return func(c *api.Context) {
			services.Serve(c.W, c.R, c.DB, c.P, endpoint)
		}
	}
	r.Get("/services", handle("list"))
	r.Get("/services/{uuid}", handle("service"))
	r.Get("/services/{uuid}/applications", handle("applications"))
	r.Get("/services/{uuid}/applications/{app_uuid}", handle("applications"))
	r.Get("/services/{uuid}/databases", handle("databases"))
	r.Get("/services/{uuid}/databases/{database_uuid}", handle("databases"))
	r.Get("/services/{uuid}/storages", handle("storages"))
	r.Get("/services/{uuid}/activities/{activity_id}", handle("activity"))
	r.Get("/services/{uuid}/databases/{database_uuid}/imports/{activity_id}", handle("import"))

	const service = "/services/{uuid}"
	r.Write("POST /services", services.Create)
	r.Write("PATCH "+service, services.Update)
	r.Write("DELETE "+service, services.Delete)
	r.Write("POST "+service+"/start", services.Start)
	r.Write("POST "+service+"/restart", services.Restart)
	r.Write("POST "+service+"/stop", services.Stop)
	r.Write("GET "+service+"/logs", services.Logs)

	const application = service + "/applications/{app_uuid}"
	r.Write("PATCH "+application, services.UpdateApplication)
	r.Write("GET "+application+"/logs", services.Application.Logs())
	r.Write("POST "+application+"/logs", services.Application.Logs())
	r.Write("POST "+application+"/start", services.Application.Start())
	r.Write("POST "+application+"/restart", services.Application.Restart())
	r.Write("POST "+application+"/stop", services.Application.Stop())

	const database = service + "/databases/{database_uuid}"
	r.Write("PATCH "+database, services.UpdateDatabase)
	r.Write("GET "+database+"/logs", services.Database.Logs())
	r.Write("POST "+database+"/start", services.Database.Start())
	r.Write("POST "+database+"/restart", services.Database.Restart())
	r.Write("POST "+database+"/stop", services.Database.Stop())
	r.Write("POST "+database+"/imports", services.Import)
	r.Write("POST "+database+"/imports/uploads", services.UploadImport)
}
