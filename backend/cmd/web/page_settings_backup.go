package main

import (
	"app/handlers/web/backups"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) { backups.RegisterInstanceBackup(app, webshell.Jobs) })
}
