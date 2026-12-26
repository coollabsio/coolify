package main

import (
	"app/internal/webauth"
	"app/internal/webservers"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("onboarding", webservers.Onboarding)
		app.Handle("onboarding.action", webservers.OnboardingAction)
		app.Handle("onboarding.validation-step", func(c *webauth.Context) (*webauth.Response, error) {
			c.Params["server_uuid"] = c.Params["uuid"]
			return webservers.ShowValidationStep(c)
		})
		app.Handle("onboarding.activity", webservers.LayoutActivity)
	})
}
