package main

import (
	"app/internal/webauth"
	"app/internal/webdeployments"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		for _, routes := range []map[string]webauth.Handler{webdeployments.Pages(), webdeployments.Actions()} {
			for route, handler := range routes {
				app.Handle(route, handler)
			}
		}
		app.Handle("resource.domains.poll", webdeployments.PollDomains)
		app.HandleUpload("upload.static-archive", webauth.MaxUpload, webdeployments.UploadArchive)
	})
}
