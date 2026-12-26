package main

import (
	"app/handlers/web/terminal"
	"app/internal/webauth"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("terminal", terminal.Index)
		app.Handle("terminal.targets", terminal.Targets)
		app.Handle("terminal.connect", terminal.Connect)
		app.Handle("terminal.container.containers", terminal.Containers)
		app.Handle("terminal.container.connect", terminal.ResourceConnect)
		app.Handle("terminal.auth", terminal.Auth)
		app.Handle("terminal.auth.ips", terminal.AuthIPs)
		app.Handle("terminal.session", terminal.Redeem)
		app.Handle("terminal.session.check", terminal.Check)
		app.Handle("terminal.session.end", terminal.End)
		app.Handle("server.command", terminal.ServerPage)
		for _, kind := range []string{"application", "database", "service"} {
			app.Handle("project."+kind+".command", terminal.ResourcePage)
		}
	})
}
