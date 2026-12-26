package main

import (
	"net/http"

	"app/handlers/api/cloudproviders"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		a.handleWrite(routes, "POST /api/v1/cloud-tokens", cloudproviders.CreateToken)
		a.handleWrite(routes, "PATCH /api/v1/cloud-tokens/{uuid}", cloudproviders.UpdateToken)
		a.handleWrite(routes, "DELETE /api/v1/cloud-tokens/{uuid}", cloudproviders.DeleteToken)
		a.handleWrite(routes, "POST /api/v1/cloud-tokens/{uuid}/validate", cloudproviders.ValidateToken)
		a.handleWrite(routes, "POST /api/v1/cloud-init-scripts", cloudproviders.CreateScript)
		a.handleWrite(routes, "PATCH /api/v1/cloud-init-scripts/{uuid}", cloudproviders.UpdateScript)
		a.handleWrite(routes, "DELETE /api/v1/cloud-init-scripts/{uuid}", cloudproviders.DeleteScript)
		for provider, lists := range cloudproviders.Lists {
			for _, list := range lists {
				a.handleWrite(routes, "GET /api/v1/"+provider+"/"+list.Path, list.Handler(provider))
			}
			a.handleWrite(routes, "POST /api/v1/servers/"+provider, cloudproviders.CreateServer(provider))
		}
	})
}

// Unwrap gives http.ResponseController the connection, for Call.SlowReply.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
