package main

import (
	"net/http"

	"app/handlers/api/teams"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *api) registerNotifications(routes *routing.Router) {
	show := func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		teams.Notifications(w, r, a.db, a.effects, a.cloud, p)
	}
	routes.Handle("GET /api/v1/notifications/email", a.protected(show))
	routes.Handle("GET /api/v1/notifications/discord", a.protected(show))
	routes.Handle("GET /api/v1/notifications/slack", a.protected(show))
	routes.Handle("GET /api/v1/notifications/telegram", a.protected(show))
	routes.Handle("GET /api/v1/notifications/pushover", a.protected(show))
	routes.Handle("GET /api/v1/notifications/ntfy", a.protected(show))
	routes.Handle("GET /api/v1/notifications/gotify", a.protected(show))
	routes.Handle("GET /api/v1/notifications/webhook", a.protected(show))
	routes.Handle("GET /api/v1/settings/email", a.protected(show))
}
