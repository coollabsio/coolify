package routes

import (
	"app/handlers/api/tags"
	"app/internal/api"
)

func tagRoutes(r *api.Router) {
	r.Write("POST /tags", tags.Create)
	r.Write("PATCH /tags/{uuid}", tags.Update)
	r.Write("DELETE /tags/{uuid}", tags.Delete)

	r.Get("/applications/{uuid}/tags", tags.Application)
	r.Write("POST /applications/{uuid}/tags", tags.Attach("application"))
	r.Write("DELETE /applications/{uuid}/tags/{tag_uuid}", tags.Detach("application"))
	r.Get("/databases/{uuid}/tags", tags.Database)
	r.Write("POST /databases/{uuid}/tags", tags.Attach("database"))
	r.Write("DELETE /databases/{uuid}/tags/{tag_uuid}", tags.Detach("database"))
	r.Get("/services/{uuid}/tags", tags.Service)
	r.Write("POST /services/{uuid}/tags", tags.Attach("service"))
	r.Write("DELETE /services/{uuid}/tags/{tag_uuid}", tags.Detach("service"))
}
