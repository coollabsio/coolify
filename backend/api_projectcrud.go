package main

import (
	"app/handlers/api/projects"
	"go.laravel.com/crypt"
	"go.laravel.com/routing"
)

func (a *api) registerProjectCRUD(routes *routing.Router, audit *crypt.Encrypter) {
	writer := projects.Writer{DB: a.db, Effects: a.effects, Cloud: a.cloud, Audit: audit}
	routes.Handle("POST /api/v1/projects", a.protected(writer.Project))
	routes.Handle("DELETE /api/v1/projects/{uuid}", a.protected(writer.Project))
	routes.Handle("POST /api/v1/projects/{uuid}/environments", a.protected(writer.Environment))
	routes.Handle("PATCH /api/v1/projects/{uuid}/environments/{environment_name_or_uuid}", a.protected(writer.Environment))
	routes.Handle("DELETE /api/v1/projects/{uuid}/environments/{environment_name_or_uuid}", a.protected(writer.Environment))
}
