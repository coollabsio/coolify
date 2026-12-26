package api

import (
	"app/handlers/api/dns"
	"go.laravel.com/routing"
)

func (a *App) RegisterDNS(routes *routing.Router) {
	h := dns.Handler{DB: a.DB, Effects: a.Effects, Cloud: a.Cloud}
	routes.Handle("GET /api/v1/dns/zones", a.Protected(h.Zones))
	routes.Handle("GET /api/v1/applications/{uuid}/dns", a.Protected(h.Application))
	routes.Handle("GET /api/v1/services/{uuid}/dns", a.Protected(h.Service))
}
