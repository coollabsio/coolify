package main

import (
	"net/http"

	"app/internal/apiwritecloud"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		a.handleWrite(routes, "POST /api/v1/cloud-tokens", apiwritecloud.CreateToken)
		a.handleWrite(routes, "PATCH /api/v1/cloud-tokens/{uuid}", apiwritecloud.UpdateToken)
		a.handleWrite(routes, "DELETE /api/v1/cloud-tokens/{uuid}", apiwritecloud.DeleteToken)
		a.handleWrite(routes, "POST /api/v1/cloud-tokens/{uuid}/validate", apiwritecloud.ValidateToken)
		a.handleWrite(routes, "POST /api/v1/cloud-init-scripts", apiwritecloud.CreateScript)
		a.handleWrite(routes, "PATCH /api/v1/cloud-init-scripts/{uuid}", apiwritecloud.UpdateScript)
		a.handleWrite(routes, "DELETE /api/v1/cloud-init-scripts/{uuid}", apiwritecloud.DeleteScript)
		for provider, lists := range apiwritecloud.Lists {
			for _, list := range lists {
				a.handleWrite(routes, "GET /api/v1/"+provider+"/"+list.Path, list.Handler(provider))
			}
			a.handleWrite(routes, "POST /api/v1/servers/"+provider, apiwritecloud.CreateServer(provider))
		}
	})
}

// Unwrap gives http.ResponseController the connection, for Call.SlowReply.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
