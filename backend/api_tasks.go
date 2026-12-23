package main

import (
	"net/http"

	"app/internal/access"
	"app/internal/apitasks"
	"go.laravel.com/routing"
)

func (a *api) registerTasks(routes *routing.Router) {
	application := a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apitasks.Application.Serve(w, r, a.db, p)
	})
	service := a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apitasks.Service.Serve(w, r, a.db, p)
	})
	routes.Handle("GET /api/v1/applications/{uuid}/scheduled-tasks", application)
	routes.Handle("GET /api/v1/applications/{uuid}/scheduled-tasks/{task_uuid}/executions", application)
	routes.Handle("GET /api/v1/services/{uuid}/scheduled-tasks", service)
	routes.Handle("GET /api/v1/services/{uuid}/scheduled-tasks/{task_uuid}/executions", service)
}
