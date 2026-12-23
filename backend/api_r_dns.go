package main

import (
	"app/internal/apidns"
	"go.laravel.com/routing"
)

func (a *api) registerDNS(routes *routing.Router) {
	h := apidns.Handler{DB: a.db, Effects: a.effects, Cloud: a.cloud}
	routes.Handle("GET /api/v1/dns/zones", a.protected(h.Zones))
	routes.Handle("GET /api/v1/applications/{uuid}/dns", a.protected(h.Application))
	routes.Handle("GET /api/v1/services/{uuid}/dns", a.protected(h.Service))
}
