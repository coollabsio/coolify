package main

import (
	"app/internal/webauth"
	"app/internal/webterminal"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("terminal", webterminal.Index)
		app.Handle("terminal.targets", webterminal.Targets)
		app.Handle("terminal.connect", webterminal.Connect)
		app.Handle("terminal.container.containers", webterminal.Containers)
		app.Handle("terminal.container.connect", webterminal.ResourceConnect)
		app.Handle("terminal.auth", webterminal.Auth)
		app.Handle("terminal.auth.ips", webterminal.AuthIPs)
		app.Handle("terminal.session", webterminal.Redeem)
		app.Handle("terminal.session.check", webterminal.Check)
		app.Handle("terminal.session.end", webterminal.End)
		app.Handle("server.command", webterminal.ServerPage)
		for _, kind := range []string{"application", "database", "service"} {
			app.Handle("project."+kind+".command", webterminal.ResourcePage)
		}
	})
}
