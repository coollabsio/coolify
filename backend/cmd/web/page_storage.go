package main

import (
	"app/internal/webauth"
	"app/internal/webshell"
	"app/internal/webstorage"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) { webstorage.Register(app, webshell.Jobs) })
}
