package main

import (
	"app/internal/apiwriteapps"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		for path, kind := range map[string]apiwriteapps.Kind{
			"public": apiwriteapps.Public, "private-deploy-key": apiwriteapps.DeployKey,
			"private-github-app": apiwriteapps.GithubApp, "private-gitea-app": apiwriteapps.GiteaApp,
			"dockerfile": apiwriteapps.Dockerfile, "dockerimage": apiwriteapps.Image,
		} {
			a.handleWrite(routes, "POST /api/v1/applications/"+path, apiwriteapps.Create(kind))
		}
		a.handleWrite(routes, "POST /api/v1/applications/archive", apiwriteapps.CreateArchiveSite)
		a.handleWrite(routes, "POST /api/v1/applications/archive/uploads", apiwriteapps.UploadArchive)
		a.handleWrite(routes, "POST /api/v1/applications/archive/uploads/s3", apiwriteapps.PrepareArchiveUpload)
		a.handleWrite(routes, "POST /api/v1/applications/{uuid}/archive", apiwriteapps.DeployArchive)
		a.handleWrite(routes, "PATCH /api/v1/applications/{uuid}", apiwriteapps.Update)
		a.handleWrite(routes, "DELETE /api/v1/applications/{uuid}", apiwriteapps.Delete)
	})
}
