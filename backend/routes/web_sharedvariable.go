package routes

import (
	"app/handlers/web/sharedvariables"
	"app/internal/webauth"
)

func webSharedVariableRoutes(app *webauth.App) {
	app.Handle("shared-variables.index", sharedvariables.Index)
	app.Handle("shared-variables.project.index", sharedvariables.Projects)
	app.Handle("shared-variables.environment.index", sharedvariables.Environments)
	app.Handle("shared-variables.server.index", sharedvariables.Servers)

	app.Handle("shared-variables.team.index", sharedvariables.Show)
	app.Handle("shared-variables.team.store", sharedvariables.Store)
	app.Handle("shared-variables.team.dev-view", sharedvariables.SaveLines)
	app.Handle("shared-variables.team.canvas", sharedvariables.Canvas)
	app.Handle("shared-variables.team.canvas.store", sharedvariables.StoreFromCanvas)

	app.Handle("shared-variables.project.show", sharedvariables.Show)
	app.Handle("shared-variables.project.store", sharedvariables.Store)
	app.Handle("shared-variables.project.dev-view", sharedvariables.SaveLines)
	app.Handle("shared-variables.project.canvas", sharedvariables.Canvas)
	app.Handle("shared-variables.project.canvas.store", sharedvariables.StoreFromCanvas)

	app.Handle("shared-variables.environment.show", sharedvariables.Show)
	app.Handle("shared-variables.environment.store", sharedvariables.Store)
	app.Handle("shared-variables.environment.dev-view", sharedvariables.SaveLines)
	app.Handle("shared-variables.environment.canvas", sharedvariables.Canvas)
	app.Handle("shared-variables.environment.canvas.store", sharedvariables.StoreFromCanvas)

	app.Handle("shared-variables.server.show", sharedvariables.Show)
	app.Handle("shared-variables.server.store", sharedvariables.Store)
	app.Handle("shared-variables.server.dev-view", sharedvariables.SaveLines)
	app.Handle("shared-variables.server.canvas", sharedvariables.Canvas)
	app.Handle("shared-variables.server.canvas.store", sharedvariables.StoreFromCanvas)

	app.Handle("shared-variables.variable.values", sharedvariables.WithVariable("read", sharedvariables.Values))
	app.Handle("shared-variables.variable.copy", sharedvariables.WithVariable("read", sharedvariables.Copy))
	app.Handle("shared-variables.variable.update", sharedvariables.WithVariable("write", sharedvariables.Update))
	app.Handle("shared-variables.variable.lock", sharedvariables.WithVariable("write", sharedvariables.Lock))
	app.Handle("shared-variables.variable.delete", sharedvariables.WithVariable("write", sharedvariables.Delete))
}
