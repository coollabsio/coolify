package routes

import (
	"app/handlers/web/changelog"
	"app/handlers/web/realtime"
	"app/handlers/web/search"
	"app/handlers/web/servers"
	"app/handlers/web/upgrade"
	"app/internal/webauth"
)

func webShellRoutes(app *webauth.App) {
	app.Handle("GET broadcasting/auth", realtime.Authorize)

	app.Handle("shell.search.index", search.Index)
	app.Handle("shell.search.create-form", search.CreateForm)
	app.Handle("shell.search.servers", search.ForWriters(search.Servers))
	app.Handle("shell.search.destinations", search.ForWriters(search.Destinations))
	app.Handle("shell.search.projects", search.ForWriters(search.Projects))
	app.Handle("shell.search.environments", search.ForWriters(search.Environments))
	app.Handle("shell.search.choose", search.ForWriters(search.Choose))
	app.Handle("shell.search.project", search.StoreProject)
	app.Handle("shell.search.team", search.StoreTeam)

	app.Handle("shell.whats-new.index", changelog.Index)
	app.Handle("shell.whats-new.read", changelog.Read)
	app.Handle("shell.whats-new.read-all", changelog.ReadAll)
	app.Handle("shell.whats-new.announcement.dismiss", changelog.DismissAnnouncement)
	app.Handle("shell.whats-new.fetch", changelog.Fetch)
	app.Handle("shell.upgrade.status", upgrade.Status)
	app.Handle("shell.upgrade.start", upgrade.Start)

	app.Handle("onboarding", servers.Onboarding)
	app.Handle("onboarding.action", servers.OnboardingAction)
	app.Handle("onboarding.validation-step", servers.OnboardingValidationStep)
	app.Handle("onboarding.activity", servers.LayoutActivity)
}
