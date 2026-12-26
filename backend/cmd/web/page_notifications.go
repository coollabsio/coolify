package main

import (
	"app/internal/webauth"
	"app/internal/webnotifications"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) { webnotifications.Register(app, webshell.Jobs) })
}
