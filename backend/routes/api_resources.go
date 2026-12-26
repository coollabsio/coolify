package routes

import (
	"app/handlers/api/resources"
	"app/internal/api"
)

func resourceRoutes(r *api.Router) {
	r.Get("/resources", func(c *api.Context) {
		resources.Serve(c.W, c.R, c.DB, c.P)
	})

	for _, kind := range []string{"application", "database", "service"} {
		r.Write("POST /"+kind+"s/{uuid}/move", resources.Move(kind))
		r.Write("POST /"+kind+"s/{uuid}/clone", resources.Clone(kind))
		r.Write("POST /"+kind+"s/{uuid}/migrate", resources.Migrate(kind))
	}
}
