package routes

import (
	"app/handlers/api/servers"
	"app/internal/api"
)

func serverRoutes(r *api.Router) {
	r.Core("/servers/{uuid}/resources", servers.Resources)
	r.Get("/servers", servers.Index)
	r.Get("/servers/{uuid}", servers.Show)
	r.Get("/servers/{uuid}/domains", servers.Domains)
	r.Get("/servers/{uuid}/docker-cleanup", servers.DockerCleanup)
	r.Get("/servers/{uuid}/docker-cleanup/executions", servers.DockerCleanupExecutions)
	r.Get("/servers/{uuid}/cloudflare-tunnel", servers.CloudflareTunnel)
	r.Get("/servers/{uuid}/sentinel", servers.Sentinel)
	r.Get("/servers/{uuid}/log-drains", servers.LogDrains)
	r.Get("/servers/{uuid}/image-scanning", servers.ImageScanning)
	r.Get("/servers/{uuid}/transfer", servers.Transfer)
	r.Get("/servers/{uuid}/proxy", servers.Proxy)

	r.Write("POST /servers", servers.Create)
	r.Write("PATCH /servers/{uuid}", servers.Update)
	r.Write("DELETE /servers/{uuid}", servers.Delete)
	r.Write("POST /servers/{uuid}/validate", servers.Validate)
	r.Write("POST /servers/{uuid}/host-key/reset", servers.ResetHostKey)
	r.Write("GET /servers/import/check", servers.CheckImport)
	r.Write("POST /servers/import", servers.Import)
	r.Write("POST /servers/{uuid}/transfer/complete", servers.CompleteTransfer)
	r.Write("POST /servers/{uuid}/migrate", servers.Migrate)
	r.Terminal("POST /servers/{uuid}/exec", servers.Exec)
	// Sentinel signs in with its own token, so only the limit of the api group applies.
	r.Limited("POST /sentinel/push", servers.PushSentinel)

	r.Write("PATCH /servers/{uuid}/docker-cleanup", servers.UpdateDockerCleanup)
	r.Write("POST /servers/{uuid}/docker-cleanup/run", servers.RunDockerCleanup)
	r.Write("PATCH /servers/{uuid}/image-scanning", servers.UpdateImageScanning)
	r.Write("PATCH /servers/{uuid}/log-drains", servers.UpdateLogDrains)
	r.Write("PATCH /servers/{uuid}/sentinel", servers.UpdateSentinel)
	r.Write("PATCH /servers/{uuid}/cloudflare-tunnel", servers.UpdateTunnel)
	r.Write("POST /servers/{uuid}/cloudflare-tunnel/enable", servers.SwitchTunnel(true))
	r.Write("POST /servers/{uuid}/cloudflare-tunnel/disable", servers.SwitchTunnel(false))
	r.Write("GET /servers/{uuid}/registries", servers.ListRegistries)
	r.Write("POST /servers/{uuid}/registries", servers.LoginRegistry)
	r.Write("DELETE /servers/{uuid}/registries/{registry}", servers.LogoutRegistry)
	r.Write("POST /servers/{uuid}/registries/{registry}/check", servers.CheckRegistry)
	r.Write("PATCH /servers/{uuid}/proxy", servers.UpdateProxy)
	r.Write("PUT /servers/{uuid}/proxy/configuration", servers.SaveProxyConfiguration)
	r.Write("POST /servers/{uuid}/proxy/restart", servers.RestartProxy)
}
