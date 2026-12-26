package api

import (
	"app/handlers/api/credentials"
	"app/handlers/api/secrets"
	"go.laravel.com/routing"
)

func (a *App) RegisterCredentials(routes *routing.Router) {
	h := credentials.Handler{DB: a.DB, Effects: a.Effects, Cloud: a.Cloud}
	s := secrets.Handler{DB: a.DB}
	routes.Handle("GET /api/v1/security/integration-tokens", a.Protected(h.Tokens))
	routes.Handle("GET /api/v1/security/integration-tokens/{uuid}", a.Protected(h.Tokens))
	routes.Handle("GET /api/v1/s3-storages", a.Protected(h.Storages))
	routes.Handle("GET /api/v1/s3-storages/{uuid}", a.Protected(h.Storages))
	routes.Handle("GET /api/v1/applications/{uuid}/secret-manager", a.Protected(s.Manager))
	routes.Handle("GET /api/v1/services/{uuid}/secret-manager", a.Protected(s.Manager))
	routes.Handle("GET /api/v1/databases/{uuid}/secret-manager", a.Protected(s.Manager))
}
