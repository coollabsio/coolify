package routes

import (
	"app/handlers/web/deployments"
	"app/handlers/web/domains"
	"app/handlers/web/previews"
	resources "app/handlers/web/resources"
	"app/handlers/web/services"
	"app/handlers/web/support"
	"app/handlers/web/tasks"
	"app/internal/webauth"
)

func webDeploymentRoutes(app *webauth.App) {
	applicationAndService := []string{"application", "service"}

	// Deployments
	app.Handle("project.application.deployment.index", deployments.ApplicationPage(deployments.Index))
	app.Handle("project.application.deployment.show", deployments.ApplicationPage(deployments.Show))
	app.Handle("resource.deployments.history", support.InUnit(deployments.History))
	app.Handle("resource.deployments.state", deployments.OfDeployment(deployments.ShowState))
	app.Handle("resource.deployments.debug", deployments.OfDeployment(deployments.ToggleDebug))
	app.Handle("resource.deployments.cancel", deployments.OfDeployment(deployments.Cancel))
	app.Handle("resource.deployments.force-start", deployments.OfDeployment(deployments.ForceStart))
	app.Handle("resource.deployments.deploy-anyway", deployments.OfDeployment(deployments.DeployAnyway))
	app.Handle("resource.deployments.export", deployments.OfDeployment(deployments.Export))
	app.Handle("resource.deployments.download-all", deployments.OfDeployment(deployments.DownloadAll))

	// Static archive
	app.HandleUpload("upload.static-archive", webauth.MaxUpload, deployments.UploadArchive)
	app.Handle("project.application.general.archive.prepare-s3", deployments.ArchiveAction(deployments.PrepareArchive))
	app.Handle("project.application.general.archive.deploy", deployments.ArchiveAction(deployments.DeployArchive))

	// Rollback, source, scaling and servers
	app.Handle("project.application.rollback", deployments.Rollback.Show)
	app.Handle("project.application.rollback.images", resources.Action("view", deployments.RollbackImages))
	app.Handle("project.application.rollback.settings", resources.Action("update", deployments.SaveRetention))
	app.Handle("project.application.rollback.deploy", resources.Action("deploy", deployments.DeployRollback))
	app.Handle("project.application.source", deployments.Source.Show)
	app.Handle("project.application.source.save", resources.Action("", deployments.SaveSource))
	app.Handle("project.application.scaling", deployments.Scaling.Show)
	app.Handle("project.application.scaling.save", resources.Action("update", deployments.SaveScaling))
	app.Handle("project.application.scaling.stop", deployments.ServerAction("deploy", deployments.StopOnServer))
	app.Handle("project.application.scaling.redeploy", deployments.ServerAction("deploy", deployments.RedeployOnServer))
	app.Handle("project.application.scaling.promote", deployments.ServerAction("update", deployments.PromoteServer))
	app.Handle("project.application.scaling.add", deployments.ServerAction("update", deployments.AddServer))
	app.Handle("project.application.scaling.remove", resources.Action("update", deployments.RemoveServer))
	app.Handle("project.database.servers", deployments.Servers.Show)

	// Webhooks and vulnerabilities
	app.Handle("project.application.webhooks", deployments.Webhooks.Show)
	app.Handle("project.database.webhooks", deployments.Webhooks.Show)
	app.Handle("project.service.webhooks", deployments.Webhooks.Show)
	app.Handle("project.application.webhooks.save", resources.Action("update", deployments.SaveWebhooks))
	app.Handle("project.application.webhooks.generate", resources.Action("update", deployments.GenerateWebhook))
	app.Handle("project.application.vulnerabilities", deployments.Vulnerabilities.Show)
	app.Handle("project.database.vulnerabilities", deployments.Vulnerabilities.Show)
	app.Handle("project.service.vulnerabilities", deployments.Vulnerabilities.Show)
	app.Handle("project.application.vulnerabilities.post-quantum", resources.Action("view", deployments.CheckPostQuantum))

	// Preview deployments
	app.Handle("project.application.preview-deployments", previews.PreviewDeployments.Show)
	app.Handle("project.application.preview-deployments.settings", resources.Action("update", previews.SaveSettings))
	app.Handle("project.application.preview-deployments.fork-approval", resources.Action("update", previews.SaveForkApproval))
	app.Handle("project.application.preview-deployments.approve", resources.Action("", previews.ApproveCommit))
	app.Handle("project.application.preview-deployments.template", resources.Action("update", previews.SaveTemplate))
	app.Handle("project.application.preview-deployments.pull-requests", resources.Action("update", previews.LoadPullRequests))
	app.Handle("project.application.preview-deployments.add", resources.Action("", previews.Add))
	app.Handle("project.application.preview-deployments.deploy", resources.Action("deploy", previews.Deploy))
	app.Handle("project.application.preview-deployments.manual", resources.Action("deploy", previews.DeployManually))
	app.Handle("project.application.preview-deployments.stop", resources.Action("deploy", previews.Stop))
	app.Handle("project.application.preview-deployments.delete", resources.Action("delete", previews.Delete))
	app.Handle("project.application.preview-deployments.docker-tag", resources.Action("update", previews.SaveTag))
	app.Handle("project.application.preview-deployments.domains", resources.Action("", previews.ChangeDomains))

	// Domains
	app.Handle("project.application.domains", domains.ApplicationDomains.Show)
	app.Handle("project.service.domains", domains.ServiceDomains.Show)
	app.Handle("resource.domains.poll", domains.Poll)
	action(app, applicationAndService, "domains.add", resources.Action("", domains.Add))
	action(app, applicationAndService, "domains.generate", resources.Action("", domains.Generate))
	action(app, applicationAndService, "domains.update", resources.Action("", domains.Update))
	action(app, applicationAndService, "domains.regenerate", resources.Action("", domains.RegenerateHost))
	action(app, applicationAndService, "domains.remove", resources.Action("", domains.Remove))
	action(app, applicationAndService, "domains.check-dns", resources.Action("", domains.CheckDNS))
	action(app, applicationAndService, "domains.setting", resources.Action("", domains.SaveSetting))
	action(app, applicationAndService, "domains.dns.proposals", resources.Action("", domains.ShowProposals))
	action(app, applicationAndService, "domains.dns.create", resources.Action("", domains.CreateRecord))
	action(app, applicationAndService, "domains.dns.replace", resources.Action("", domains.ReplaceRecord))
	action(app, applicationAndService, "domains.dns.finished", resources.Action("", domains.RecordFinished))
	action(app, applicationAndService, "domains.cloudflare.open", resources.Action("", domains.OpenCloudflare))
	action(app, applicationAndService, "domains.cloudflare.apply", resources.Action("", domains.ApplyCloudflare))

	// Scheduled tasks
	app.Handle("project.application.scheduled-tasks", tasks.Open("application"))
	app.Handle("project.service.scheduled-tasks", tasks.Open("service"))
	app.Handle("project.application.scheduled-tasks.show", tasks.ScheduledTasks.Show)
	app.Handle("project.service.scheduled-tasks.show", tasks.ScheduledTasks.Show)
	action(app, applicationAndService, "scheduled-tasks.add", resources.Action("update", tasks.Store))
	action(app, applicationAndService, "scheduled-tasks.update", tasks.TaskAction("update", tasks.Update))
	action(app, applicationAndService, "scheduled-tasks.toggle", tasks.TaskAction("update", tasks.Toggle))
	action(app, applicationAndService, "scheduled-tasks.execute", tasks.TaskAction("update", tasks.Execute))
	action(app, applicationAndService, "scheduled-tasks.delete", tasks.TaskAction("delete", tasks.Delete))
	action(app, applicationAndService, "scheduled-tasks.executions", tasks.TaskAction("view", tasks.Executions))
	action(app, applicationAndService, "scheduled-tasks.download", tasks.TaskAction("update", tasks.DownloadLog))

	// Services
	app.Handle("project.service.configuration", services.Configuration.Show)
	app.Handle("project.service.configuration.save", resources.Action("update", services.Save))
	app.Handle("project.service.configuration.network", resources.Action("update", services.Switch("connectToDockerNetwork", "connect_to_docker_network", "Service settings saved.")))
	app.Handle("project.service.configuration.label-escape", resources.Action("update", services.Switch("isContainerLabelEscapeEnabled", "is_container_label_escape_enabled", "Service updated successfully")))
	app.Handle("project.service.configuration.compose.validate", resources.Action("update", services.ValidateCompose))
	app.Handle("project.service.template", services.Template.Show)
	app.Handle("project.service.template.dismiss", resources.Action("update", services.DismissTemplate))
	app.Handle("project.service.template.seed", resources.Action("view", services.SeedTemplate))
	app.Handle("project.service.template.apply", resources.Action("update", services.ApplyTemplate))
	app.Handle("project.service.template.replace-all", resources.Action("update", services.ReplaceTemplate))
	app.Handle("project.service.template.apply-editor", resources.Action("update", services.ApplyTemplateEditor))
	app.Handle("project.service.template.restore", resources.Action("update", services.RestoreRevision))
	app.Handle("project.service.index", support.InUnit(services.OpenPart))
	app.Handle("project.service.index.advanced", support.InUnit(services.OpenPart))
	app.Handle("project.service.stack.save", services.PartAction(services.SavePart))
	app.Handle("project.service.stack.restart", services.PartAction(services.RestartPart))
	app.Handle("project.service.stack.public-access", services.PartAction(services.PublishPart))
	app.Handle("project.service.stack.delete", services.PartAction(services.DeletePart))
	app.Handle("project.service.stack.convert", services.PartAction(services.ConvertPart))
	app.Handle("project.service.stack.proxy-logs", services.PartAction(services.PartLogs))
	app.Handle("project.service.stack.proxy-logs.copy", services.PartAction(services.PartLogsExport(false)))
	app.Handle("project.service.stack.proxy-logs.download", services.PartAction(services.PartLogsExport(true)))
}
