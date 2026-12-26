package routes

import (
	"app/handlers/api/cloudproviders"
	"app/internal/api"
)

func cloudProviderRoutes(r *api.Router) {
	read := func(c *api.Context) {
		cloudproviders.Serve(c.W, c.R, c.DB, c.P, c.Effects, c.Cloud)
	}
	r.Get("/github-apps", read)
	r.Get("/gitlab-apps", read)
	r.Get("/gitea-apps", read)
	r.Get("/cloud-tokens", read)
	r.Get("/cloud-tokens/{uuid}", read)
	r.Get("/cloud-init-scripts", read)
	r.Get("/cloud-init-scripts/{uuid}", read)

	r.Write("POST /cloud-tokens", cloudproviders.CreateToken)
	r.Write("PATCH /cloud-tokens/{uuid}", cloudproviders.UpdateToken)
	r.Write("DELETE /cloud-tokens/{uuid}", cloudproviders.DeleteToken)
	r.Write("POST /cloud-tokens/{uuid}/validate", cloudproviders.ValidateToken)
	r.Write("POST /cloud-init-scripts", cloudproviders.CreateScript)
	r.Write("PATCH /cloud-init-scripts/{uuid}", cloudproviders.UpdateScript)
	r.Write("DELETE /cloud-init-scripts/{uuid}", cloudproviders.DeleteScript)
	for provider, lists := range cloudproviders.Lists {
		for _, list := range lists {
			r.Write("GET /"+provider+"/"+list.Path, list.Handler(provider))
		}
		r.Write("POST /servers/"+provider, cloudproviders.CreateServer(provider))
	}
}
