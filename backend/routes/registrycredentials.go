package routes

import (
	"app/handlers/api/nodes"
	"app/handlers/api/registrycredentials"
	"app/internal/api"
)

// registryCredentialRoutes are the logins that the applications of a cluster can use.
func registryCredentialRoutes(r *api.Router) {
	r.Write("GET /registry-credentials", nodes.InUse(registrycredentials.Index))
	r.Write("POST /registry-credentials", nodes.InUse(registrycredentials.Create))
	r.Write("GET /registry-credentials/{uuid}", nodes.InUse(registrycredentials.Show))
	r.Write("PATCH /registry-credentials/{uuid}", nodes.InUse(registrycredentials.Update))
	r.Write("DELETE /registry-credentials/{uuid}", nodes.InUse(registrycredentials.Delete))
}
