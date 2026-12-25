package main

import (
	_ "embed"
	"net/http"

	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/webaccount"
	"app/internal/webauth"
)

// sprite is App\Support\Reicons::sprite().
//
//go:embed reicons.svg
var sprite []byte

// withSprite answers the icon sprite, which is outside the web middleware in PHP too.
func withSprite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/reicons.svg" || r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "immutable, max-age=31536000, public")
		_, _ = w.Write(sprite)
	})
}

func init() {
	webaccount.Jobs = jobs
	pages = append(pages, webaccount.Register, func(app *webauth.App) {
		app.Handle("shell.whats-new.index", whatsNew)
		app.Handle("shell.whats-new.read", readChange)
		app.Handle("shell.whats-new.read-all", readAllChanges)
		app.Handle("shell.whats-new.announcement.dismiss", dismissAnnouncement)
		app.Handle("shell.whats-new.fetch", func(c *webauth.Context) (*webauth.Response, error) {
			if c.App.Env != "local" {
				return c.Empty(http.StatusNoContent), nil
			}
			if err := jobs(c).Queue.Push(c, handoff.Job{Class: `App\Jobs\PullChangelog`}); err != nil {
				return nil, err
			}
			return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "success", "title", "Success", "description", "Changelog fetch initiated! Check back in a few moments.")))
		})
		app.Handle("shell.upgrade.status", upgradeStatus)
		app.Handle("shell.upgrade.start", startUpgrade)
	})
}
