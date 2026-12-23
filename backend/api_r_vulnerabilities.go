package main

import (
	"app/internal/apivulnerabilities"
	"go.laravel.com/routing"
)

func (a *api) registerVulnerabilities(routes *routing.Router) {
	h := apivulnerabilities.Handler{DB: a.db}
	routes.Handle("GET /api/v1/vulnerabilities", a.protected(h.List))
	routes.Handle("GET /api/v1/applications/{uuid}/vulnerabilities", a.protected(h.Application))
	routes.Handle("GET /api/v1/databases/{uuid}/vulnerabilities", a.protected(h.Database))
	routes.Handle("GET /api/v1/services/{uuid}/vulnerabilities", a.protected(h.Service))
}
