package routes

import (
	"app/handlers/web/dashboard"
	"app/internal/webauth"
)

func webDashboardRoutes(app *webauth.App) {
	app.Handle("dashboard", dashboard.Show)
	app.Handle("dashboard.stars.destroy", dashboard.DestroyStar)
	app.Handle("dashboard.stars.reorder", dashboard.ReorderStars)
	app.Handle("dashboard.canvas", dashboard.Canvas)
	app.Handle("dashboard.traffic", dashboard.Traffic)
	app.Handle("analytics", dashboard.Analytics)
	app.Handle("analytics.data", dashboard.AnalyticsData)
	app.Handle("backups", dashboard.Backups)
	app.Handle("backups.data", dashboard.BackupsData)
	app.Handle("deployments.index", dashboard.Deployments)
	app.Handle("metrics", dashboard.Metrics)
	app.Handle("metrics.data", dashboard.MetricsData)
	app.Handle("metrics.enable", dashboard.EnableMetrics)
	app.Handle("security", dashboard.Security)
	app.Handle("security.data", dashboard.SecurityData)
	app.Handle("usage", dashboard.Usage)
	app.Handle("usage.live", dashboard.UsageLive)
	app.Handle("vulnerabilities", dashboard.Vulnerabilities)
	app.Handle("vulnerabilities.data", dashboard.VulnerabilitiesData)
	app.Handle("vulnerabilities.export", dashboard.ExportVulnerabilities)
}
