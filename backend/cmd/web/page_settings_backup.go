package main

import (
	"app/internal/webauth"
	"app/internal/webdata"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) { webdata.RegisterInstanceBackup(app, webshell.Jobs) })
}
