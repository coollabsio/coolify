package main

import (
	_ "embed"
	"net/http"

	"app/handlers/web/changelog"
	"app/handlers/web/upgrade"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("shell.whats-new.index", changelog.Index)
		app.Handle("shell.whats-new.read", changelog.Read)
		app.Handle("shell.whats-new.read-all", changelog.ReadAll)
		app.Handle("shell.whats-new.announcement.dismiss", changelog.DismissAnnouncement)
		app.Handle("shell.whats-new.fetch", func(c *webauth.Context) (*webauth.Response, error) {
			if c.App.Env != "local" {
				return c.Empty(http.StatusNoContent), nil
			}
			if err := webshell.Jobs(c).Queue.Push(c, handoff.Job{Class: `App\Jobs\PullChangelog`}); err != nil {
				return nil, err
			}
			return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "success", "title", "Success", "description", "Changelog fetch initiated! Check back in a few moments.")))
		})
		app.Handle("shell.upgrade.status", upgrade.Status)
		app.Handle("shell.upgrade.start", upgrade.Start)
	})
}
