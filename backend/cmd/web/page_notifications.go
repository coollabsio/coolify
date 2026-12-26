package main

import (
	"app/handlers/web/notifications"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) { notifications.Register(app, webshell.Jobs) })
}
