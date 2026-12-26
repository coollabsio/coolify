package main

import (
	"app/handlers/api/servers"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		const server = " /api/v1/servers/{uuid}/"
		a.handleWrite(routes, "PATCH"+server+"docker-cleanup", servers.UpdateDockerCleanup)
		a.handleWrite(routes, "POST"+server+"docker-cleanup/run", servers.RunDockerCleanup)
		a.handleWrite(routes, "PATCH"+server+"image-scanning", servers.UpdateImageScanning)
		a.handleWrite(routes, "PATCH"+server+"log-drains", servers.UpdateLogDrains)
		a.handleWrite(routes, "PATCH"+server+"sentinel", servers.UpdateSentinel)
		a.handleWrite(routes, "PATCH"+server+"cloudflare-tunnel", servers.UpdateTunnel)
		a.handleWrite(routes, "POST"+server+"cloudflare-tunnel/enable", servers.SwitchTunnel(true))
		a.handleWrite(routes, "POST"+server+"cloudflare-tunnel/disable", servers.SwitchTunnel(false))
		a.handleWrite(routes, "GET"+server+"registries", servers.ListRegistries)
		a.handleWrite(routes, "POST"+server+"registries", servers.LoginRegistry)
		a.handleWrite(routes, "DELETE"+server+"registries/{registry}", servers.LogoutRegistry)
		a.handleWrite(routes, "POST"+server+"registries/{registry}/check", servers.CheckRegistry)
		a.handleWrite(routes, "PATCH"+server+"proxy", servers.UpdateProxy)
		a.handleWrite(routes, "PUT"+server+"proxy/configuration", servers.SaveProxyConfiguration)
		a.handleWrite(routes, "POST"+server+"proxy/restart", servers.RestartProxy)
	})
}
