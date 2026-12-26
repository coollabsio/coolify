package api

import (
	"net/http"

	"app/handlers/api/teams"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterNotifications(routes *routing.Router) {
	show := func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		teams.Notifications(w, r, a.DB, a.Effects, a.Cloud, p)
	}
	routes.Handle("GET /api/v1/notifications/email", a.Protected(show))
	routes.Handle("GET /api/v1/notifications/discord", a.Protected(show))
	routes.Handle("GET /api/v1/notifications/slack", a.Protected(show))
	routes.Handle("GET /api/v1/notifications/telegram", a.Protected(show))
	routes.Handle("GET /api/v1/notifications/pushover", a.Protected(show))
	routes.Handle("GET /api/v1/notifications/ntfy", a.Protected(show))
	routes.Handle("GET /api/v1/notifications/gotify", a.Protected(show))
	routes.Handle("GET /api/v1/notifications/webhook", a.Protected(show))
	routes.Handle("GET /api/v1/settings/email", a.Protected(show))
}
