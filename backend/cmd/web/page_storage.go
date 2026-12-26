package main

import (
	"app/handlers/web/s3storages"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) { s3storages.Register(app, webshell.Jobs) })
}
