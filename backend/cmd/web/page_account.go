package main

import (
	_ "embed"
	"net/http"

	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webreply"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	webreply.Jobs = webshell.Jobs
	routes.Pages = append(routes.Pages, routes.RegisterAccountTemp, func(app *webauth.App) {
		app.Handle("shell.whats-new.index", whatsNew)
		app.Handle("shell.whats-new.read", readChange)
		app.Handle("shell.whats-new.read-all", readAllChanges)
		app.Handle("shell.whats-new.announcement.dismiss", dismissAnnouncement)
		app.Handle("shell.whats-new.fetch", func(c *webauth.Context) (*webauth.Response, error) {
			if c.App.Env != "local" {
				return c.Empty(http.StatusNoContent), nil
			}
			if err := webshell.Jobs(c).Queue.Push(c, handoff.Job{Class: `App\Jobs\PullChangelog`}); err != nil {
				return nil, err
			}
			return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "success", "title", "Success", "description", "Changelog fetch initiated! Check back in a few moments.")))
		})
		app.Handle("shell.upgrade.status", upgradeStatus)
		app.Handle("shell.upgrade.start", startUpgrade)
	})
}
