package main

import (
	"net/http"

	"app/handlers/api/audit"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *api) registerAudit(routes *routing.Router) {
	routes.Handle("GET /api/v1/audit-events", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		audit.List(w, r, a.db, p)
	}))
}
