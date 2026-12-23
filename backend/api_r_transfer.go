package main

import (
	"net/http"

	"app/internal/access"
	"app/internal/apiservers"
	"go.laravel.com/routing"
)

func (a *api) registerTransfer(routes *routing.Router) {
	routes.Handle("GET /api/v1/servers/{uuid}/transfer", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apiservers.Transfer(w, r, a.db, p)
	}))
}
