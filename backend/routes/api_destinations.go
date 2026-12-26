package routes

import (
	"app/handlers/api/destinations"
	"app/internal/api"
)

func destinationRoutes(r *api.Router) {
	read := func(c *api.Context) {
		destinations.Serve(c.W, c.R, c.DB, c.P)
	}
	r.Get("/destinations", read)
	r.Get("/destinations/{uuid}", read)
	r.Get("/servers/{server_uuid}/destinations", read)
	r.Write("POST /servers/{server_uuid}/destinations", destinations.Create)
	r.Write("PATCH /destinations/{uuid}", destinations.Update)
	r.Write("DELETE /destinations/{uuid}", destinations.Delete)
}
