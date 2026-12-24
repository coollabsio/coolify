package main

import (
	"app/internal/apiwriteops"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		const server = " /api/v1/servers/{uuid}/"
		a.handleWrite(routes, "PATCH"+server+"docker-cleanup", apiwriteops.UpdateDockerCleanup)
		a.handleWrite(routes, "POST"+server+"docker-cleanup/run", apiwriteops.RunDockerCleanup)
		a.handleWrite(routes, "PATCH"+server+"image-scanning", apiwriteops.UpdateImageScanning)
		a.handleWrite(routes, "PATCH"+server+"log-drains", apiwriteops.UpdateLogDrains)
		a.handleWrite(routes, "PATCH"+server+"sentinel", apiwriteops.UpdateSentinel)
		a.handleWrite(routes, "PATCH"+server+"cloudflare-tunnel", apiwriteops.UpdateTunnel)
		a.handleWrite(routes, "POST"+server+"cloudflare-tunnel/enable", apiwriteops.SwitchTunnel(true))
		a.handleWrite(routes, "POST"+server+"cloudflare-tunnel/disable", apiwriteops.SwitchTunnel(false))
		a.handleWrite(routes, "GET"+server+"registries", apiwriteops.ListRegistries)
		a.handleWrite(routes, "POST"+server+"registries", apiwriteops.LoginRegistry)
		a.handleWrite(routes, "DELETE"+server+"registries/{registry}", apiwriteops.LogoutRegistry)
		a.handleWrite(routes, "POST"+server+"registries/{registry}/check", apiwriteops.CheckRegistry)
		a.handleWrite(routes, "PATCH"+server+"proxy", apiwriteops.UpdateProxy)
		a.handleWrite(routes, "PUT"+server+"proxy/configuration", apiwriteops.SaveProxyConfiguration)
		a.handleWrite(routes, "POST"+server+"proxy/restart", apiwriteops.RestartProxy)
	})
}
