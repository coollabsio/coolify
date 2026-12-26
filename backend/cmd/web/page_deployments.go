package main

import (
	"app/handlers/web/deployments"
	"app/handlers/web/domains"
	"app/internal/webauth"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		for _, routes := range []map[string]webauth.Handler{deployments.Pages(), deployments.Actions()} {
			for route, handler := range routes {
				app.Handle(route, handler)
			}
		}
		app.Handle("resource.domains.poll", domains.Poll)
		app.HandleUpload("upload.static-archive", webauth.MaxUpload, deployments.UploadArchive)
	})
}
