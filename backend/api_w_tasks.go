package main

import (
	"app/internal/apiwritetasks"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		for _, kind := range []string{"application", "service"} {
			tasks := "/api/v1/" + kind + "s/{uuid}/scheduled-tasks"
			a.handleWrite(routes, "POST "+tasks, apiwritetasks.Create(kind))
			a.handleWrite(routes, "PATCH "+tasks+"/{task_uuid}", apiwritetasks.Update(kind))
			a.handleWrite(routes, "DELETE "+tasks+"/{task_uuid}", apiwritetasks.Delete(kind))
			a.handleWrite(routes, "POST "+tasks+"/{task_uuid}/execute", apiwritetasks.Execute(kind))
		}
	})
}
