package api

import (
	"app/handlers/api/credentials"
	"go.laravel.com/routing"
)

func (a *App) RegisterKeys(routes *routing.Router) {
	h := credentials.Keys{DB: a.DB, Effects: a.Effects, Cloud: a.Cloud}
	routes.Handle("GET /api/v1/security/keys", a.Protected(h.Serve))
	routes.Handle("GET /api/v1/security/keys/{uuid}", a.Protected(h.Serve))
}
