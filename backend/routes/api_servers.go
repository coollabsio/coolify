package routes

import (
	"app/handlers/api/servers"
	"app/internal/api"
)

func serverRoutes(r *api.Router) {
	r.Core("/servers/{uuid}/resources", func(c *api.Context) { servers.Resources(c.W, c.R, c.DB, c.P, c.R.PathValue("uuid")) })
	read := func(c *api.Context) {
		servers.Serve(c.W, c.R, c.DB, c.P, c.Effects, c.Cloud)
	}
	r.Get("/servers", read)
	r.Get("/servers/{uuid}", read)
	r.Get("/servers/{uuid}/domains", read)
	r.Get("/servers/{uuid}/docker-cleanup", read)
	r.Get("/servers/{uuid}/docker-cleanup/executions", read)
	r.Get("/servers/{uuid}/cloudflare-tunnel", read)
	r.Get("/servers/{uuid}/sentinel", read)
	r.Get("/servers/{uuid}/log-drains", read)
	r.Get("/servers/{uuid}/image-scanning", read)

	r.Get("/servers/{uuid}/transfer", func(c *api.Context) {
		servers.Transfer(c.W, c.R, c.DB, c.P)
	})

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

	const server = " /servers/{uuid}/"
	r.Write("PATCH"+server+"docker-cleanup", servers.UpdateDockerCleanup)
	r.Write("POST"+server+"docker-cleanup/run", servers.RunDockerCleanup)
	r.Write("PATCH"+server+"image-scanning", servers.UpdateImageScanning)
	r.Write("PATCH"+server+"log-drains", servers.UpdateLogDrains)
	r.Write("PATCH"+server+"sentinel", servers.UpdateSentinel)
	r.Write("PATCH"+server+"cloudflare-tunnel", servers.UpdateTunnel)
	r.Write("POST"+server+"cloudflare-tunnel/enable", servers.SwitchTunnel(true))
	r.Write("POST"+server+"cloudflare-tunnel/disable", servers.SwitchTunnel(false))
	r.Write("GET"+server+"registries", servers.ListRegistries)
	r.Write("POST"+server+"registries", servers.LoginRegistry)
	r.Write("DELETE"+server+"registries/{registry}", servers.LogoutRegistry)
	r.Write("POST"+server+"registries/{registry}/check", servers.CheckRegistry)
	r.Write("PATCH"+server+"proxy", servers.UpdateProxy)
	r.Write("PUT"+server+"proxy/configuration", servers.SaveProxyConfiguration)
	r.Write("POST"+server+"proxy/restart", servers.RestartProxy)

	r.Get("/servers/{uuid}/proxy", func(c *api.Context) {
		servers.Proxy(c.W, c.R, c.DB, c.P)
	})
}
