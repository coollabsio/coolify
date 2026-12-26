package api

import (
	"app/handlers/api/vulnerabilities"
	"go.laravel.com/routing"
)

func (a *App) RegisterVulnerabilities(routes *routing.Router) {
	h := vulnerabilities.Handler{DB: a.DB}
	routes.Handle("GET /api/v1/vulnerabilities", a.Protected(h.List))
	routes.Handle("GET /api/v1/applications/{uuid}/vulnerabilities", a.Protected(h.Application))
	routes.Handle("GET /api/v1/databases/{uuid}/vulnerabilities", a.Protected(h.Database))
	routes.Handle("GET /api/v1/services/{uuid}/vulnerabilities", a.Protected(h.Service))
}
