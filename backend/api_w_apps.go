package main

import (
	"app/handlers/api/applications"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		for path, kind := range map[string]applications.Kind{
			"public": applications.Public, "private-deploy-key": applications.DeployKey,
			"private-github-app": applications.GithubApp, "private-gitea-app": applications.GiteaApp,
			"dockerfile": applications.Dockerfile, "dockerimage": applications.Image,
		} {
			a.handleWrite(routes, "POST /api/v1/applications/"+path, applications.Create(kind))
		}
		a.handleWrite(routes, "POST /api/v1/applications/archive", applications.CreateArchiveSite)
		a.handleWrite(routes, "POST /api/v1/applications/archive/uploads", applications.UploadArchive)
		a.handleWrite(routes, "POST /api/v1/applications/archive/uploads/s3", applications.PrepareArchiveUpload)
		a.handleWrite(routes, "POST /api/v1/applications/{uuid}/archive", applications.DeployArchive)
		a.handleWrite(routes, "PATCH /api/v1/applications/{uuid}", applications.Update)
		a.handleWrite(routes, "DELETE /api/v1/applications/{uuid}", applications.Delete)
	})
}
