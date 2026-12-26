package routes

import (
	"app/handlers/api/services"
	"app/internal/api"
)

func serviceRoutes(r *api.Router) {
	r.Get("/services", services.Index)
	r.Get("/services/{uuid}", services.Show)
	r.Get("/services/{uuid}/applications", services.Applications)
	r.Get("/services/{uuid}/applications/{app_uuid}", services.ShowApplication)
	r.Get("/services/{uuid}/databases", services.Databases)
	r.Get("/services/{uuid}/databases/{database_uuid}", services.ShowDatabase)
	r.Get("/services/{uuid}/storages", services.Storages)
	r.Get("/services/{uuid}/activities/{activity_id}", services.ShowActivity)
	r.Get("/services/{uuid}/databases/{database_uuid}/imports/{activity_id}", services.ImportStatus)

	r.Write("POST /services", services.Create)
	r.Write("PATCH /services/{uuid}", services.Update)
	r.Write("DELETE /services/{uuid}", services.Delete)
	r.Write("POST /services/{uuid}/start", services.Start)
	r.Write("POST /services/{uuid}/restart", services.Restart)
	r.Write("POST /services/{uuid}/stop", services.Stop)
	r.Write("GET /services/{uuid}/logs", services.Logs)

	r.Write("PATCH /services/{uuid}/applications/{app_uuid}", services.UpdateApplication)
	r.Write("GET /services/{uuid}/applications/{app_uuid}/logs", services.Application.Logs())
	r.Write("POST /services/{uuid}/applications/{app_uuid}/logs", services.Application.Logs())
	r.Write("POST /services/{uuid}/applications/{app_uuid}/start", services.Application.Start())
	r.Write("POST /services/{uuid}/applications/{app_uuid}/restart", services.Application.Restart())
	r.Write("POST /services/{uuid}/applications/{app_uuid}/stop", services.Application.Stop())

	r.Write("PATCH /services/{uuid}/databases/{database_uuid}", services.UpdateDatabase)
	r.Write("GET /services/{uuid}/databases/{database_uuid}/logs", services.Database.Logs())
	r.Write("POST /services/{uuid}/databases/{database_uuid}/start", services.Database.Start())
	r.Write("POST /services/{uuid}/databases/{database_uuid}/restart", services.Database.Restart())
	r.Write("POST /services/{uuid}/databases/{database_uuid}/stop", services.Database.Stop())
	r.Write("POST /services/{uuid}/databases/{database_uuid}/imports", services.Import)
	r.Write("POST /services/{uuid}/databases/{database_uuid}/imports/uploads", services.UploadImport)
}
