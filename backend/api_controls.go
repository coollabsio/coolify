package main

import (
	"net/http"

	"app/internal/access"
	"go.laravel.com/routing"
)

// Former control URLs remain readable solely to direct callers to POST.
// Like PHP, apply the operation's ability check before returning 405.
func (a *api) registerControls(routes *routing.Router) {
	postRequired := a.protected(func(w http.ResponseWriter, _ *http.Request, _ access.Principal) {
		w.Header().Set("Allow", "POST")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache, private")
		w.WriteHeader(http.StatusMethodNotAllowed)
		w.Write([]byte(`{"message":"This endpoint has changed to a POST request."}`))
	})
	for _, path := range []string{"disable", "deploy", "servers/{uuid}/validate"} {
		routes.Handle("GET /api/v1/"+path, postRequired)
	}
	for _, resource := range []string{"applications/{uuid}", "databases/{uuid}", "services/{uuid}", "services/{uuid}/applications/{app_uuid}"} {
		for _, action := range []string{"start", "restart", "stop"} {
			routes.Handle("GET /api/v1/"+resource+"/"+action, postRequired)
		}
	}
}
