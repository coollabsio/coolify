package main

import (
	"app/handlers/web/servers"
	"app/internal/webauth"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("onboarding", servers.Onboarding)
		app.Handle("onboarding.action", servers.OnboardingAction)
		app.Handle("onboarding.validation-step", func(c *webauth.Context) (*webauth.Response, error) {
			c.Params["server_uuid"] = c.Params["uuid"]
			return servers.ShowValidationStep(c)
		})
		app.Handle("onboarding.activity", servers.LayoutActivity)
	})
}
