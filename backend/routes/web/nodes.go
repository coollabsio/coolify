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
	app.Handle("node.workloads", nodes.Workloads)
	app.HandleSlow("node.workloads.actions", nodes.WorkloadsAction)
	app.Handle("node.containers", nodes.Containers)
	app.HandleSlow("node.containers.refresh", nodes.ContainersRefresh)
	app.Handle("node.sentinel", nodes.Sentinel)
	app.HandleSlow("node.sentinel.actions", nodes.SentinelAction)
	app.Handle("node.command", nodes.TerminalPage)
	app.Handle("node.terminal.connect", nodes.TerminalConnect)
	app.Handle("node.metrics", nodes.Metrics)
	app.HandleSlow("node.metrics.toggle", nodes.MetricsToggle)
	app.HandleSlow("node.metrics.data", nodes.MetricsData)
	app.Handle("node.danger", nodes.Danger)
	app.Handle("node.danger.destroy", nodes.DangerDestroy)
	app.Handle("node.internal-dns", nodes.InternalDNS)
	app.Handle("node.activity", nodes.Activity)
	app.Handle("node.activity.list", nodes.ActivityList)
	app.HandleSlow("node.activity.retry", nodes.ActivityRetry)
	app.Handle("node.logs", nodes.Logs)
	app.HandleSlow("node.logs.events", nodes.LogsEvents)
}
