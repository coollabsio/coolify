package routes

import (
	"app/handlers/web/create"
	"app/handlers/web/projects"
	"app/internal/webauth"
)

func webProjectRoutes(app *webauth.App) {
	app.Handle("project.index", projects.Index)
	app.Handle("project.index.store", projects.Store)
	app.Handle("project.show", projects.Show)
	app.Handle("project.edit", projects.Edit)
	app.Handle("project.edit.update", projects.Update)
	app.Handle("project.destroy", projects.Destroy)
	app.HandleUpload("project.icon.store", 32<<20, projects.StoreIcon)
	app.Handle("project.icon.destroy", projects.DestroyIcon)
	app.Handle("project.icon", projects.Icon)
	app.Handle("project.clone-me", projects.Clone)
	app.Handle("project.clone-me.store", projects.StoreClone)
	app.Handle("project.canvas.index", projects.IndexCanvas)
	app.Handle("project.canvas.index.store", projects.StoreFromCanvas)
	app.Handle("project.canvas", projects.Canvas)
	app.Handle("project.canvas.environment.store", projects.StoreEnvironmentFromCanvas)

	app.Handle("project.environment.store", projects.StoreEnvironment)
	app.Handle("project.environment.edit", projects.EditEnvironment)
	app.Handle("project.environment.update", projects.UpdateEnvironment)
	app.Handle("project.environment.destroy", projects.Destroy)
	app.Handle("project.environment.canvas", projects.EnvironmentCanvas)
	app.Handle("project.resource.index", projects.Resources)
	app.Handle("project.resource.index.rows", projects.RefreshResources)

	app.Handle("project.environment.configuration", projects.Configuration)
	app.Handle("project.environment.configuration.export", projects.ExportConfiguration)
	app.Handle("project.environment.configuration.connect.preview", projects.PreviewConnect)
	app.Handle("project.environment.configuration.connect", projects.ConnectRepository)
	app.Handle("project.environment.configuration.server.preview", projects.PreviewConfigServer)
	app.Handle("project.environment.configuration.server", projects.ChangeConfigServer)
	app.Handle("project.environment.configuration.auto-apply", projects.WithLink("", projects.SetAutoApply))
	app.Handle("project.environment.configuration.suspend", projects.WithLink("Link suspended. Settings can be edited in Coolify again.", projects.Suspend))
	app.Handle("project.environment.configuration.resume", projects.WithLink("Link resumed. coolify.json manages this environment again.", projects.Resume))
	app.Handle("project.environment.configuration.disconnect", projects.WithLink("Disconnected. The resources stay and can be edited in Coolify.", projects.Disconnect))
	app.Handle("project.environment.configuration.resume.preview", projects.PreviewResume)
	app.Handle("project.environment.configuration.approve", projects.ApproveRevision)
	app.Handle("project.environment.configuration.release", projects.WithLink("", projects.Release))
	app.Handle("project.environment.configuration.retry", projects.RetryRevision)

	app.Handle("project.resource.create", create.Show)
	app.Handle("project.resource.create.store", create.Store)
	app.Handle("project.resource.create.choose", create.Choose)
	app.Handle("project.resource.create.application", create.StoreApplication)
	app.Handle("project.resource.create.static-archive.prepare-s3", create.PrepareArchive)
	app.Handle("project.resource.create.public", create.CheckPublic)
	app.Handle("project.resource.create.repositories", create.Repositories)
	app.Handle("project.resource.create.branches", create.Branches)
	app.Handle("project.resource.create.scan", create.Scan)
	app.Handle("project.resource.create.config-plan", create.PlanConfigFile)
	app.Handle("project.resource.create.config-create", create.StoreFromConfigFile)
}
