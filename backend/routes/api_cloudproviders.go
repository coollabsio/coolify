package routes

import (
	"app/handlers/api/cloudproviders"
	"app/internal/api"
)

func cloudProviderRoutes(r *api.Router) {
	r.Get("/cloud-tokens", cloudproviders.ListTokens)
	r.Get("/cloud-tokens/{uuid}", cloudproviders.ShowToken)
	r.Get("/cloud-init-scripts", cloudproviders.ListScripts)
	r.Get("/cloud-init-scripts/{uuid}", cloudproviders.ShowScript)

	r.Write("POST /cloud-tokens", cloudproviders.CreateToken)
	r.Write("PATCH /cloud-tokens/{uuid}", cloudproviders.UpdateToken)
	r.Write("DELETE /cloud-tokens/{uuid}", cloudproviders.DeleteToken)
	r.Write("POST /cloud-tokens/{uuid}/validate", cloudproviders.ValidateToken)
	r.Write("POST /cloud-init-scripts", cloudproviders.CreateScript)
	r.Write("PATCH /cloud-init-scripts/{uuid}", cloudproviders.UpdateScript)
	r.Write("DELETE /cloud-init-scripts/{uuid}", cloudproviders.DeleteScript)

	r.Write("POST /servers/hetzner", cloudproviders.CreateServer("hetzner"))
	r.Write("POST /servers/digitalocean", cloudproviders.CreateServer("digitalocean"))
	r.Write("POST /servers/vultr", cloudproviders.CreateServer("vultr"))
	r.Write("POST /servers/hostinger", cloudproviders.CreateServer("hostinger"))
	// What each provider offers, for example "GET /hetzner/locations".
	for provider, lists := range cloudproviders.Lists {
		for _, list := range lists {
			r.Write("GET /"+provider+"/"+list.Path, list.Handler(provider))
		}
	}
}
