package api

import (
	"app/handlers/api/projects"
	"go.laravel.com/crypt"
	"go.laravel.com/routing"
)

func (a *App) RegisterProjectCRUD(routes *routing.Router, audit *crypt.Encrypter) {
	writer := projects.Writer{DB: a.DB, Effects: a.Effects, Cloud: a.Cloud, Audit: audit}
	routes.Handle("POST /api/v1/projects", a.Protected(writer.Project))
	routes.Handle("DELETE /api/v1/projects/{uuid}", a.Protected(writer.Project))
	routes.Handle("POST /api/v1/projects/{uuid}/environments", a.Protected(writer.Environment))
	routes.Handle("PATCH /api/v1/projects/{uuid}/environments/{environment_name_or_uuid}", a.Protected(writer.Environment))
	routes.Handle("DELETE /api/v1/projects/{uuid}/environments/{environment_name_or_uuid}", a.Protected(writer.Environment))
}
