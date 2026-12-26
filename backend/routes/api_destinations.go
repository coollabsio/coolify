package routes

import (
	"app/handlers/api/destinations"
	"app/internal/api"
)

func destinationRoutes(r *api.Router) {
	r.Get("/destinations", destinations.Index)
	r.Get("/destinations/{uuid}", destinations.Show)
	r.Get("/servers/{server_uuid}/destinations", destinations.OfServer)
	r.Write("POST /servers/{server_uuid}/destinations", destinations.Create)
	r.Write("PATCH /destinations/{uuid}", destinations.Update)
	r.Write("DELETE /destinations/{uuid}", destinations.Delete)
}
