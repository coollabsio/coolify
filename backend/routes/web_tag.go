package routes

import (
	"app/handlers/web/tags"
	"app/internal/webauth"
)

func webTagRoutes(app *webauth.App) {
	app.Handle("tags.show", tags.Show)
	app.Handle("tags.store", tags.Store)
	app.Handle("tags.deployments", tags.WithTag(tags.Deployments))
	app.Handle("tags.resources", tags.WithTag(tags.Resources))
	app.Handle("tags.resources.toggle", tags.WithTag(tags.ToggleResource))
	app.Handle("tags.destroy", tags.WithTag(tags.Destroy))
	app.Handle("tags.redeploy", tags.WithTag(tags.Redeploy))
	app.Handle("tags.canvas", tags.Canvas)
	app.Handle("tags.canvas.store", tags.StoreFromCanvas)
}
