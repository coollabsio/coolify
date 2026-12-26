package routes

import (
	"app/handlers/api/tasks"
	apitasks "app/handlers/api/tasks"
	"app/internal/api"
)

func taskRoutes(r *api.Router) {
	application := func(c *api.Context) {
		tasks.Application.Serve(c.W, c.R, c.DB, c.P)
	}
	service := func(c *api.Context) {
		tasks.Service.Serve(c.W, c.R, c.DB, c.P)
	}
	r.Get("/applications/{uuid}/scheduled-tasks", application)
	r.Get("/applications/{uuid}/scheduled-tasks/{task_uuid}/executions", application)
	r.Get("/services/{uuid}/scheduled-tasks", service)
	r.Get("/services/{uuid}/scheduled-tasks/{task_uuid}/executions", service)

	for _, kind := range []string{"application", "service"} {
		tasks := "/" + kind + "s/{uuid}/scheduled-tasks"
		r.Write("POST "+tasks, apitasks.Create(kind))
		r.Write("PATCH "+tasks+"/{task_uuid}", apitasks.Update(kind))
		r.Write("DELETE "+tasks+"/{task_uuid}", apitasks.Delete(kind))
		r.Write("POST "+tasks+"/{task_uuid}/execute", apitasks.Execute(kind))
	}
}
