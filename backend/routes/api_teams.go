package routes

import (
	"app/handlers/api/teams"
	"app/internal/api"
)

func teamRoutes(r *api.Router) {
	team := func(c *api.Context) { teams.Show(c.W, c.R, c.DB, c.P) }
	for _, path := range []string{"tags", "teams", "teams/current", "team"} {
		r.Core("/"+path, team)
	}
	r.Get("/teams/{id}", func(c *api.Context) {
		teams.Team(c.W, c.R, c.DB, c.P)
	})
	members := func(c *api.Context) {
		teams.Members(c.W, c.R, c.DB, c.P)
	}
	r.Get("/team/members", members)
	r.Get("/teams/current/members", members)
	r.Get("/teams/{id}/members", members)

	show := func(c *api.Context) {
		teams.Notifications(c.W, c.R, c.DB, c.Effects, c.Cloud, c.P)
	}
	r.Get("/notifications/email", show)
	r.Get("/notifications/discord", show)
	r.Get("/notifications/slack", show)
	r.Get("/notifications/telegram", show)
	r.Get("/notifications/pushover", show)
	r.Get("/notifications/ntfy", show)
	r.Get("/notifications/gotify", show)
	r.Get("/notifications/webhook", show)
	r.Get("/settings/email", show)

	for _, channel := range []string{"discord", "email", "gotify", "ntfy", "pushover", "slack", "telegram", "webhook"} {
		r.Write("PATCH /notifications/"+channel, teams.UpdateChannel(channel))
	}
	r.Write("PATCH /team", teams.UpdateTeam)
	r.Write("PATCH /settings/email", teams.UpdateInstanceEmail)
}
