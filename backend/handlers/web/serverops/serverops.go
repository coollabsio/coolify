// Package serverops serves the web pages that operate a server: destinations, proxy, security, certificates, tunnel,
// registries, Docker cleanup and image scans.
package serverops

import (
	"database/sql"

	"app/internal/webauth"
)

// Register adds the routes to the app.
func Register(app *webauth.App) {
	app.Handle("destination.index", DestinationIndex)
	app.Handle("destination.show", DestinationShow)
	app.Handle("destination.danger", DestinationShow)
	app.Handle("destination.resources", DestinationResources)
	app.Handle("destination.store", DestinationStore)
	app.Handle("destination.update", DestinationUpdate)
	app.Handle("destination.destroy", DestinationDestroy)

	app.Handle("server.proxy", ProxyPage)
	app.Handle("server.proxy.select", ServerAction(ProxySelect))
	app.Handle("server.proxy.switch", ServerAction(ProxySwitch))
	app.Handle("server.proxy.settings", ServerAction(ProxySettings))
	app.Handle("server.proxy.redirect", ServerAction(ProxyRedirect))
	app.Handle("server.proxy.unknown-host-status", Authorized(ServerAction(ProxyUnknownHostStatus)))
	app.Handle("server.proxy.error-page.reset", ServerAction(ProxyResetErrorPage))
	app.Handle("server.proxy.save", ServerAction(ProxySave))
	app.Handle("server.proxy.configuration", ProxyConfiguration)
	app.Handle("server.proxy.configuration.reset", ServerAction(ProxyResetConfiguration))
	app.Handle("server.proxy.configuration.versions.diff", ProxyVersionDiff)
	app.Handle("server.proxy.configuration.versions.restore", ProxyRestoreVersion)

	app.Handle("server.proxy.certificates", CertificatesPage)
	app.Handle("server.proxy.certificates.load", CertificatesLoad)
	app.Handle("server.proxy.certificates.delete", ServerAction(CertificateDelete))
	app.Handle("server.proxy.certificates.delete-unused", ServerAction(CertificatesDeleteUnused))
	app.Handle("server.proxy.certificates.renew", CertificateRenew)
	app.Handle("server.proxy.certificates.backups.restore", ServerAction(CertificateBackupRestore))
	app.Handle("server.proxy.certificates.backups.delete", ServerAction(CertificateBackupDelete))

	app.Handle("server.proxy.dynamic-confs", DynamicPage)
	app.Handle("server.proxy.dynamic-confs.list", DynamicList)
	app.Handle("server.proxy.dynamic-confs.save", DynamicSave)
	app.Handle("server.proxy.dynamic-confs.delete", ServerAction(DynamicDelete))

	app.Handle("server.destinations", ServerDestinationsPage)
	app.Handle("server.destinations.store", ServerDestinationsStore)
	app.Handle("server.destinations.scan", ServerDestinationsScan)
	app.Handle("server.destinations.add", ServerDestinationsAdd)

	app.Handle("server.security", SecurityPage)
	app.Handle("server.security.host-key.change", ChangeHostKey)
	app.Handle("server.security.terminal.toggle", ToggleTerminal)
	app.Handle("server.security.connection", SecurityConnection)
	app.Handle("server.security.post-quantum.check", CheckPostQuantum)
	app.Handle("server.security.image-scanning", MovedPage("server.security.vulnerabilities", ""))
	app.Handle("server.security.terminal-access", MovedPage("server.security", "#server-terminal-access-section"))
	app.Handle("server.security.host-key", MovedPage("server.security", "#server-host-key-section"))

	app.Handle("server.security.patches", PatchesPage)
	app.Handle("server.security.patches.save", PatchesSave)
	app.Handle("server.security.patches.state", PatchesState)
	app.Handle("server.security.patches.check", PatchesCheck)
	app.Handle("server.security.patches.auto-updates", PatchesAutomatic)
	app.Handle("server.security.patches.auto-updates.log", PatchesLog)
	app.Handle("server.security.patches.update", PatchesUpdate)
	app.Handle("server.security.patches.remove-unused", PatchesRemoveUnused)
	app.Handle("server.security.patches.reboot", PatchesReboot)
	app.Handle("server.security.patches.test-email", PatchesTestEmail)

	app.Handle("server.ca-certificate", CaCertificatePage)
	app.Handle("server.ca-certificate.save", CaCertificateSave)
	app.Handle("server.ca-certificate.regenerate", CaCertificateRegenerate)

	app.Handle("server.docker-cleanup", DockerCleanupPage)
	app.Handle("server.docker-cleanup.update", DockerCleanupUpdate)
	app.Handle("server.docker-cleanup.run", DockerCleanupRun)
	app.Handle("server.docker-cleanup.executions", DockerCleanupExecutions)
	app.Handle("server.docker-cleanup.download", DockerCleanupDownload)

	app.Handle("server.docker-images", DockerImagesPage)
	app.Handle("server.docker-images.list", DockerImagesList)
	app.Handle("server.docker-images.delete", DockerImagesDelete)

	app.Handle("server.cloudflare-tunnel", TunnelPage)
	app.Handle("server.cloudflare-tunnel.manual", ServerAction(TunnelManual))
	app.Handle("server.cloudflare-tunnel.disable", ServerAction(TunnelDisable))
	app.Handle("server.cloudflare-tunnel.update", ServerAction(TunnelUpdate))
	app.Handle("server.cloudflare-tunnel.automated", ServerAction(TunnelAutomated))
	app.Handle("server.cloudflare-tunnel.api", TunnelAPI)
	app.Handle("server.cloudflare-tunnel.replace-dns", TunnelReplaceDNS)
	app.Handle("server.cloudflare-tunnel.tokens", TunnelToken)

	app.Handle("registries.index", RegistriesPage)
	app.Handle("registries.login", RegistriesLogin)
	app.Handle("server.registries", ServerRegistries)
	app.Handle("registries.server.rows", RegistryRows)
	app.Handle("registries.server.test", RegistryTest)
	app.Handle("registries.server.logout", RegistryLogout)
	app.Handle("registries.server.login", RegistryLogin)

	app.Handle("server.security.vulnerabilities", ImageScanningPage)
	app.Handle("server.image-scanning.state", ImageScanningState)
	app.Handle("server.image-scanning.enable", ScanAction("", ImageScanningEnable))
	app.Handle("server.image-scanning.disable", ScanAction("", ImageScanningDisable))
	app.Handle("server.image-scanning.prepare", ScanAction("", ImageScanningPrepare))
	app.Handle("server.image-scanning.delete-data", ImageScanningDeleteData)
	app.Handle("server.image-scanning.limit", ImageScanningLimit)
	app.Handle("server.image-scanning.host", ImageScanningHost)
	app.Handle("server.image-scanning.host.export", ImageScanningHostExport)
	app.Handle("server.image-scanning.host.scan", ImageScanningHostScan)
	app.Handle("server.image-scanning.host.update-package", ImageScanningUpdatePackage)

	app.Handle("server.proxy.logs", ProxyLogsPage)
	app.Handle("server.proxy-logs.logs", ProxyLogs)
	app.Handle("server.proxy-logs.copy", ProxyLogsExport(false))
	app.Handle("server.proxy-logs.download", ProxyLogsExport(true))
}

func scan(c *webauth.Context, query string, each func(*sql.Rows) error, args ...any) error {
	rows, err := c.App.DB.QueryContext(c, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := each(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// adminOf is $user->isAdminOfTeam().
func adminOf(c *webauth.Context, team int64) bool {
	membership := c.User.TeamByID(team)
	return membership != nil && membership.Admin()
}
