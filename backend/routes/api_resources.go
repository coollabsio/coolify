package routes

import (
	"app/handlers/api/resources"
	"app/internal/api"
)

func resourceRoutes(r *api.Router) {
	r.Get("/resources", resources.Index)

	r.Write("POST /applications/{uuid}/move", resources.Move("application"))
	r.Write("POST /applications/{uuid}/clone", resources.Clone("application"))
	r.Write("POST /applications/{uuid}/migrate", resources.Migrate("application"))
	r.Write("POST /databases/{uuid}/move", resources.Move("database"))
	r.Write("POST /databases/{uuid}/clone", resources.Clone("database"))
	r.Write("POST /databases/{uuid}/migrate", resources.Migrate("database"))
	r.Write("POST /services/{uuid}/move", resources.Move("service"))
	r.Write("POST /services/{uuid}/clone", resources.Clone("service"))
	r.Write("POST /services/{uuid}/migrate", resources.Migrate("service"))
}
