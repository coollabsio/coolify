package routes

import (
	"app/handlers/web/resources"
	"app/internal/webauth"
)

func webResourceRoutes(app *webauth.App) {
	// The frame of a resource.
	app.Handle("resource.layout.status", resources.LayoutStatus)
	app.Handle("resource.layout.check", resources.CheckLayout)
	app.Handle("resource.layout.star", resources.ToggleStar)
	app.HandleSlow("resource.layout.action", resources.LayoutAction) // It also loads a Compose file.
	app.Handle("resource.layout.activity", resources.LayoutActivity)

	// General.
	app.Handle("project.application.configuration", resources.ApplicationGeneral.Show)
	app.HandleSlow("project.application.general.save", resources.Action("update", resources.SaveApplication))
	app.Handle("project.application.general.instant-save", resources.Action("update", resources.InstantSaveApplication))
	app.HandleSlow("project.application.general.build-pack", resources.Action("update", resources.ChangeBuildPack))
	app.Handle("project.application.general.nginx", resources.Action("update", resources.GenerateNginx))
	app.Handle("project.application.general.reset-labels", resources.Action("update", resources.ResetLabels))
	app.HandleSlow("project.application.general.load-compose", resources.Action("update", resources.LoadComposeFile))
	app.Handle("project.application.general.internal-hostname", resources.Action("view", resources.InternalHostname))
	app.Handle("project.application.general.recommendations.apply", resources.Action("update", resources.ApplyRecommendation))
	app.Handle("project.application.general.recommendations.dismiss", resources.Action("update", resources.DismissRecommendation(true)))
	app.Handle("project.application.general.recommendations.restore", resources.Action("update", resources.DismissRecommendation(false)))

	app.Handle("project.database.configuration", resources.DatabaseGeneral.Show)
	app.Handle("project.database.general.save", resources.Action("", resources.SaveDatabase))
	app.Handle("project.database.general.public", resources.Action("update", resources.SaveDatabasePublicAccess))
	app.Handle("project.database.general.log-drain", resources.Action("update", resources.SaveDatabaseLogDrain))
	app.Handle("project.database.general.ssl", resources.Action("update", resources.SaveDatabaseSSL))
	app.Handle("project.database.general.ssl.regenerate", resources.Action("update", resources.RegenerateDatabaseSSL))
	app.Handle("project.database.general.init-scripts.add", resources.Action("", resources.AddInitScript))
	app.Handle("project.database.general.init-scripts.save", resources.Action("", resources.SaveInitScript))
	app.Handle("project.database.general.init-scripts.delete", resources.Action("", resources.DeleteInitScript))
	app.Handle("project.database.general.keep-data-volume", resources.Action("", resources.KeepClickhouseVolume))
	app.Handle("project.database.general.proxy-logs", resources.Action("", resources.ReadDatabaseProxyLogs))
	app.Handle("project.database.general.proxy-logs.copy", resources.Action("", resources.CopyDatabaseProxyLogs))
	app.Handle("project.database.general.proxy-logs.download", resources.Action("", resources.DownloadDatabaseProxyLogs))
	app.Handle("project.database.general.sqlite.connect", resources.Action("", resources.ConnectSQLiteApplication))
	app.Handle("project.database.general.sqlite.unlink", resources.Action("", resources.UnlinkSQLiteApplication))

	// Advanced and Swarm.
	app.Handle("project.application.advanced", resources.Advanced.Show)
	app.HandleSlow("project.application.advanced.save", resources.Action("", resources.SaveAdvanced))
	app.Handle("project.application.swarm", resources.Swarm.Show)
	app.Handle("project.application.swarm.save", resources.Action("", resources.SaveSwarm))

	// Healthcheck.
	app.Handle("project.application.healthcheck", resources.HealthCheck.Show)
	app.Handle("project.application.healthcheck.save", resources.Action("update", resources.SaveHealthCheck))
	app.Handle("project.application.healthcheck.toggle", resources.Action("update", resources.ToggleHealthCheck))
	app.Handle("project.database.healthcheck", resources.DatabaseHealthCheck.Show)
	app.Handle("project.database.healthcheck.save", resources.Action("update", resources.SaveDatabaseHealthCheck))
	app.Handle("project.database.healthcheck.toggle", resources.Action("update", resources.ToggleDatabaseHealthCheck))

	// Resource Limits.
	app.Handle("project.application.resource-limits", resources.ResourceLimits.Show)
	app.Handle("project.database.resource-limits", resources.ResourceLimits.Show)
	action(app, []string{"application", "database"}, "resource-limits.save", resources.Action("update", resources.SaveLimits))

	// Maintenance Mode.
	app.Handle("project.application.maintenance", resources.Maintenance.Show)
	app.Handle("project.service.maintenance", resources.Maintenance.Show)
	action(app, []string{"application", "service"}, "maintenance.toggle", resources.Action("update", resources.ToggleMaintenance))
	action(app, []string{"application", "service"}, "maintenance.save", resources.Action("update", resources.SaveMaintenancePage))
	action(app, []string{"application", "service"}, "maintenance.reset", resources.Action("update", resources.ResetMaintenancePage))

	// Resource Operations.
	app.Handle("project.application.resource-operations", resources.ResourceOperations.Show)
	app.Handle("project.database.resource-operations", resources.ResourceOperations.Show)
	app.Handle("project.service.resource-operations", resources.ResourceOperations.Show)
	action(app, every, "resource-operations.move", resources.Action("update", resources.MoveResource))
	action(app, every, "resource-operations.clone", resources.Action("update", resources.CloneResource))
	action(app, every, "resource-operations.migrate", resources.Action("update", resources.MigrateResource))
	action(app, every, "resource-operations.export", resources.Action("view", resources.ExportResource))

	// Tags.
	app.Handle("project.application.tags", resources.Tags.Show)
	app.Handle("project.database.tags", resources.Tags.Show)
	app.Handle("project.service.tags", resources.Tags.Show)
	action(app, every, "tags.add", resources.Action("update", resources.AddTags))
	action(app, every, "tags.attach", resources.Action("update", resources.AttachTag))
	action(app, every, "tags.detach", resources.Action("update", resources.DetachTag))

	// Danger Zone.
	app.Handle("project.application.danger", resources.Danger.Show)
	app.Handle("project.database.danger", resources.Danger.Show)
	app.Handle("project.service.danger", resources.Danger.Show)
	action(app, every, "danger.delete", resources.Action("delete", resources.DeleteResource))
	action(app, every, "danger.flush", resources.Action("", resources.Flush))

	// Logs.
	app.Handle("project.application.logs", resources.Framed(resources.LogsPage))
	app.Handle("project.database.logs", resources.Framed(resources.LogsPage))
	app.Handle("project.service.logs", resources.Framed(resources.LogsPage))
	app.Handle("resource.logs.targets", resources.LogTargets)
	app.Handle("resource.logs.read", resources.ReadLogs)
	app.Handle("resource.logs.copy", resources.CopyLogs)
	app.Handle("resource.logs.download", resources.DownloadLogs)
	app.Handle("resource.logs.timestamps", resources.SaveLogTimestamps)

	// Metrics and analytics.
	app.Handle("project.application.metrics", resources.Metrics.Show)
	app.Handle("project.database.metrics", resources.Metrics.Show)
	app.Handle("project.application.analytics", resources.Analytics.Show)
	app.Handle("project.service.analytics", resources.Analytics.Show)
	app.Handle("resource.insights.metrics", resources.MetricsData)
	app.Handle("resource.insights.analytics", resources.AnalyticsData)

	// Temporary: the sections and actions that other packages add with AddSection and AddAction.
	resources.Register(app)
}
