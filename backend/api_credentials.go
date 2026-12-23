package main

import (
	"app/internal/apicredentials"
	"go.laravel.com/routing"
)

func (a *api) registerCredentials(routes *routing.Router) {
	h := apicredentials.Handler{DB: a.db, Effects: a.effects, Cloud: a.cloud}
	routes.Handle("GET /api/v1/security/integration-tokens", a.protected(h.Tokens))
	routes.Handle("GET /api/v1/security/integration-tokens/{uuid}", a.protected(h.Tokens))
	routes.Handle("GET /api/v1/s3-storages", a.protected(h.Storages))
	routes.Handle("GET /api/v1/s3-storages/{uuid}", a.protected(h.Storages))
	routes.Handle("GET /api/v1/applications/{uuid}/secret-manager", a.protected(h.Manager))
	routes.Handle("GET /api/v1/services/{uuid}/secret-manager", a.protected(h.Manager))
	routes.Handle("GET /api/v1/databases/{uuid}/secret-manager", a.protected(h.Manager))
}
