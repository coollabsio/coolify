package api

import (
	"net/http"

	"app/handlers/api/tasks"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterTasks(routes *routing.Router) {
	application := a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		tasks.Application.Serve(w, r, a.DB, p)
	})
	service := a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		tasks.Service.Serve(w, r, a.DB, p)
	})
	routes.Handle("GET /api/v1/applications/{uuid}/scheduled-tasks", application)
	routes.Handle("GET /api/v1/applications/{uuid}/scheduled-tasks/{task_uuid}/executions", application)
	routes.Handle("GET /api/v1/services/{uuid}/scheduled-tasks", service)
	routes.Handle("GET /api/v1/services/{uuid}/scheduled-tasks/{task_uuid}/executions", service)
}
