package web

import (
	"app/handlers/web/nodes"
	"app/internal/webauth"
)

// webNodeRoutes are the pages of the servers of a cluster.
func webNodeRoutes(app *webauth.App) {
	app.Handle("node.onboarding", nodes.Onboarding)
	app.HandleSlow("node.onboarding.connect", nodes.OnboardingConnect)
	app.HandleSlow("node.onboarding.install", nodes.OnboardingInstall)
	app.Handle("node.onboarding.retry", nodes.OnboardingRetry)
	app.Handle("node.onboarding.image-storage", nodes.OnboardingImageStorage)
	app.Handle("node.show", nodes.Show)
	app.HandleSlow("node.general.actions", nodes.GeneralAction)
}
