// Package webserverops serves the web pages that operate a server: destinations, proxy, security, certificates, tunnel,
// registries, Docker cleanup and image scans.
package webserverops

import (
	"database/sql"

	"app/internal/webauth"
)

// Register adds the routes to the app.
func Register(app *webauth.App) {
	app.Handle("destination.index", destinationIndex)
	app.Handle("destination.show", destinationShow)
	app.Handle("destination.danger", destinationShow)
	app.Handle("destination.resources", destinationResources)
	app.Handle("destination.store", destinationStore)
	app.Handle("destination.update", destinationUpdate)
	app.Handle("destination.destroy", destinationDestroy)

	app.Handle("server.proxy", proxyPage)
	app.Handle("server.proxy.select", serverAction(proxySelect))
	app.Handle("server.proxy.switch", serverAction(proxySwitch))
	app.Handle("server.proxy.settings", serverAction(proxySettings))
	app.Handle("server.proxy.redirect", serverAction(proxyRedirect))
	app.Handle("server.proxy.unknown-host-status", authorized(serverAction(proxyUnknownHostStatus)))
	app.Handle("server.proxy.error-page.reset", serverAction(proxyResetErrorPage))
	app.Handle("server.proxy.save", serverAction(proxySave))
	app.Handle("server.proxy.configuration", proxyConfiguration)
	app.Handle("server.proxy.configuration.reset", serverAction(proxyResetConfiguration))
	app.Handle("server.proxy.configuration.versions.diff", proxyVersionDiff)
	app.Handle("server.proxy.configuration.versions.restore", proxyRestoreVersion)

	app.Handle("server.proxy.certificates", certificatesPage)
	app.Handle("server.proxy.certificates.load", certificatesLoad)
	app.Handle("server.proxy.certificates.delete", serverAction(certificateDelete))
	app.Handle("server.proxy.certificates.delete-unused", serverAction(certificatesDeleteUnused))
	app.Handle("server.proxy.certificates.renew", certificateRenew)
	app.Handle("server.proxy.certificates.backups.restore", serverAction(backupRestore))
	app.Handle("server.proxy.certificates.backups.delete", serverAction(backupDelete))

	app.Handle("server.proxy.dynamic-confs", dynamicPage)
	app.Handle("server.proxy.dynamic-confs.list", dynamicList)
	app.Handle("server.proxy.dynamic-confs.save", dynamicSave)
	app.Handle("server.proxy.dynamic-confs.delete", serverAction(dynamicDelete))

	app.Handle("server.destinations", serverDestinationsPage)
	app.Handle("server.destinations.store", serverDestinationsStore)
	app.Handle("server.destinations.scan", serverDestinationsScan)
	app.Handle("server.destinations.add", serverDestinationsAdd)

	app.Handle("server.security", securityPage)
	app.Handle("server.security.host-key.change", changeHostKey)
	app.Handle("server.security.terminal.toggle", toggleTerminal)
	app.Handle("server.security.connection", securityConnection)
	app.Handle("server.security.post-quantum.check", checkPostQuantum)
	app.Handle("server.security.image-scanning", movedPage("server.security.vulnerabilities", ""))
	app.Handle("server.security.terminal-access", movedPage("server.security", "#server-terminal-access-section"))
	app.Handle("server.security.host-key", movedPage("server.security", "#server-host-key-section"))

	app.Handle("server.security.patches", patchesPage)
	app.Handle("server.security.patches.save", patchesSave)
	app.Handle("server.security.patches.state", patchesState)
	app.Handle("server.security.patches.check", patchesCheck)
	app.Handle("server.security.patches.auto-updates", patchesAutomatic)
	app.Handle("server.security.patches.auto-updates.log", patchesLog)
	app.Handle("server.security.patches.update", patchesUpdate)
	app.Handle("server.security.patches.remove-unused", patchesRemoveUnused)
	app.Handle("server.security.patches.reboot", patchesReboot)
	app.Handle("server.security.patches.test-email", patchesTestEmail)

	app.Handle("server.ca-certificate", caCertificatePage)
	app.Handle("server.ca-certificate.save", caCertificateSave)
	app.Handle("server.ca-certificate.regenerate", caCertificateRegenerate)

	app.Handle("server.docker-cleanup", dockerCleanupPage)
	app.Handle("server.docker-cleanup.update", dockerCleanupUpdate)
	app.Handle("server.docker-cleanup.run", dockerCleanupRun)
	app.Handle("server.docker-cleanup.executions", dockerCleanupExecutions)
	app.Handle("server.docker-cleanup.download", dockerCleanupDownload)

	app.Handle("server.docker-images", dockerImagesPage)
	app.Handle("server.docker-images.list", dockerImagesList)
	app.Handle("server.docker-images.delete", dockerImagesDelete)

	app.Handle("server.cloudflare-tunnel", tunnelPage)
	app.Handle("server.cloudflare-tunnel.manual", serverAction(tunnelManual))
	app.Handle("server.cloudflare-tunnel.disable", serverAction(tunnelDisable))
	app.Handle("server.cloudflare-tunnel.update", serverAction(tunnelUpdate))
	app.Handle("server.cloudflare-tunnel.automated", serverAction(tunnelAutomated))
	app.Handle("server.cloudflare-tunnel.api", tunnelAPI)
	app.Handle("server.cloudflare-tunnel.replace-dns", tunnelReplaceDNS)
	app.Handle("server.cloudflare-tunnel.tokens", tunnelToken)

	app.Handle("registries.index", registriesPage)
	app.Handle("registries.login", registriesLogin)
	app.Handle("server.registries", serverRegistries)
	app.Handle("registries.server.rows", registryRows)
	app.Handle("registries.server.test", registryTest)
	app.Handle("registries.server.logout", registryLogout)
	app.Handle("registries.server.login", registryLogin)

	app.Handle("server.security.vulnerabilities", imageScanningPage)
	app.Handle("server.image-scanning.state", imageScanningState)
	app.Handle("server.image-scanning.enable", scanAction("", imageScanningEnable))
	app.Handle("server.image-scanning.disable", scanAction("", imageScanningDisable))
	app.Handle("server.image-scanning.prepare", scanAction("", imageScanningPrepare))
	app.Handle("server.image-scanning.delete-data", imageScanningDeleteData)
	app.Handle("server.image-scanning.limit", imageScanningLimit)
	app.Handle("server.image-scanning.host", imageScanningHost)
	app.Handle("server.image-scanning.host.export", imageScanningHostExport)
	app.Handle("server.image-scanning.host.scan", imageScanningHostScan)
	app.Handle("server.image-scanning.host.update-package", imageScanningUpdatePackage)

	app.Handle("server.proxy.logs", proxyLogsPage)
	app.Handle("server.proxy-logs.logs", proxyLogs)
	app.Handle("server.proxy-logs.copy", proxyLogsExport(false))
	app.Handle("server.proxy-logs.download", proxyLogsExport(true))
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
