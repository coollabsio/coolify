package serverops

import (
	"strings"

	"app/handlers/web/servers"
	"app/internal/apiwrite"
	"app/internal/containerlogs"
	"app/internal/inertia"
	"app/internal/webauth"
)

const proxyContainer = "coolify-proxy"

// ProxyLogsPage is ServerProxyLogsController::show().
func ProxyLogsPage(c *webauth.Context) (*webauth.Response, error) {
	s, missing, err := pageServer(c)
	if s == nil {
		return missing, err
	}
	status, admin := apiwrite.String(s.Proxy.Get("status")), s.Admin(c)
	path := func(action string) string { return c.Path("server.proxy-logs."+action, "uuid", s.UUID) }
	return servers.Render(c, s, "server.proxy.logs", "Server/Proxy/Logs", inertia.P(
		"title", "Proxy Logs | Coolify",
		"status", apiwrite.Headline(status), "running", strings.Contains(status, "running"),
		"canReadLogs", admin, "canExportRawLogs", admin, "container", proxyContainer,
		"timezone", s.Settings.Get("server_timezone"), "maxLines", containerlogs.MaxViewerLines,
		"urls", inertia.P("logs", path("logs"), "copy", path("copy"), "download", path("download")),
	))
}

// The log routes of the proxy container.
var (
	ProxyLogLines    = servers.ContainerLogs(proxyContainer)
	ProxyLogCopy     = servers.ContainerLogsExport(proxyContainer, false)
	ProxyLogDownload = servers.ContainerLogsExport(proxyContainer, true)
)
