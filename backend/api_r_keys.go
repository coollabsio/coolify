package main

import (
	"app/internal/apikeys"
	"go.laravel.com/routing"
)

func (a *api) registerKeys(routes *routing.Router) {
	h := apikeys.Handler{DB: a.db, Effects: a.effects, Cloud: a.cloud}
	routes.Handle("GET /api/v1/security/keys", a.protected(h.Serve))
	routes.Handle("GET /api/v1/security/keys/{uuid}", a.protected(h.Serve))
}
