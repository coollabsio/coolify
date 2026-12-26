package routes

import "app/internal/webauth"

// Pages collects the register functions of the page_<area>.go files.
var Pages []func(*webauth.App)

// Web registers the handlers of the web pages by the route names of PHP. The checks of a route come from the route table.
func Web(app *webauth.App) {
	for _, register := range Pages {
		register(app)
	}
	webAuthRoutes(app)
	webShellRoutes(app)
	webDashboardRoutes(app)
	webProjectRoutes(app)
	webSharedVariableRoutes(app)
	webTagRoutes(app)
	webCanvasRoutes(app)
	webCanvasAPIRoutes(app)
	webResourceRoutes(app)
	webDeploymentRoutes(app)
	webDataRoutes(app)
	webServerRoutes(app)
	webSettingRoutes(app)
}

// every has the kinds of resources with configuration pages.
var every = []string{"application", "database", "service"}

// action registers the handler of a mutation route for each given kind of resource, for example "tags.add".
func action(app *webauth.App, kinds []string, name string, handler webauth.Handler) {
	for _, kind := range kinds {
		app.Handle("project."+kind+"."+name, handler)
	}
}

// slowAction is action for a handler that waits for a server, for example for a clone of a Git repository.
func slowAction(app *webauth.App, kinds []string, name string, handler webauth.Handler) {
	for _, kind := range kinds {
		app.HandleSlow("project."+kind+"."+name, handler)
	}
}
