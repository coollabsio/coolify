package api

import (
	"net/http"

	"app/handlers/api/audit"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterAudit(routes *routing.Router) {
	routes.Handle("GET /api/v1/audit-events", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		audit.List(w, r, a.DB, p)
	}))
}
