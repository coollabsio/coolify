package routes

import (
	"app/handlers/api/tags"
	"app/internal/api"
)

func tagRoutes(r *api.Router) {
	r.Write("POST /tags", tags.Create)
	r.Write("PATCH /tags/{uuid}", tags.Update)
	r.Write("DELETE /tags/{uuid}", tags.Delete)
	for _, kind := range []string{"application", "database", "service"} {
		r.Write("POST /"+kind+"s/{uuid}/tags", tags.Attach(kind))
		r.Write("DELETE /"+kind+"s/{uuid}/tags/{tag_uuid}", tags.Detach(kind))
	}

	read := func(c *api.Context) {
		tags.OfResource(c.W, c.R, c.DB, c.P)
	}
	r.Get("/applications/{uuid}/tags", read)
	r.Get("/databases/{uuid}/tags", read)
	r.Get("/services/{uuid}/tags", read)
}
