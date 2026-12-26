package routes

import (
	"app/handlers/api/teams"
	"app/internal/api"
)

func teamRoutes(r *api.Router) {
	r.Core("/tags", teams.Tags)
	r.Core("/teams", teams.Index)
	r.Core("/teams/current", teams.Current)
	r.Core("/team", teams.Current)
	r.Get("/teams/{id}", teams.Show)
	r.Get("/team/members", teams.CurrentMembers)
	r.Get("/teams/current/members", teams.CurrentMembers)
	r.Get("/teams/{id}/members", teams.Members)
	r.Write("PATCH /team", teams.UpdateTeam)

	r.Get("/notifications/discord", teams.ShowChannel("discord"))
	r.Get("/notifications/email", teams.ShowChannel("email"))
	r.Get("/notifications/gotify", teams.ShowChannel("gotify"))
	r.Get("/notifications/ntfy", teams.ShowChannel("ntfy"))
	r.Get("/notifications/pushover", teams.ShowChannel("pushover"))
	r.Get("/notifications/slack", teams.ShowChannel("slack"))
	r.Get("/notifications/telegram", teams.ShowChannel("telegram"))
	r.Get("/notifications/webhook", teams.ShowChannel("webhook"))
	r.Write("PATCH /notifications/discord", teams.UpdateChannel("discord"))
	r.Write("PATCH /notifications/email", teams.UpdateChannel("email"))
	r.Write("PATCH /notifications/gotify", teams.UpdateChannel("gotify"))
	r.Write("PATCH /notifications/ntfy", teams.UpdateChannel("ntfy"))
	r.Write("PATCH /notifications/pushover", teams.UpdateChannel("pushover"))
	r.Write("PATCH /notifications/slack", teams.UpdateChannel("slack"))
	r.Write("PATCH /notifications/telegram", teams.UpdateChannel("telegram"))
	r.Write("PATCH /notifications/webhook", teams.UpdateChannel("webhook"))
	r.Get("/settings/email", teams.ShowInstanceEmail)
	r.Write("PATCH /settings/email", teams.UpdateInstanceEmail)
}
