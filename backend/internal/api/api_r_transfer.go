package api

import (
	"net/http"

	"app/handlers/api/servers"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterTransfer(routes *routing.Router) {
	routes.Handle("GET /api/v1/servers/{uuid}/transfer", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		servers.Transfer(w, r, a.DB, p)
	}))
}
