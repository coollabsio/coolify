package servers

import (
	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/servers/tunnel"
	"app/models"
)

// localhost refuses a tunnel for the server that runs Coolify.
func localhost(server *apiwrite.Resource) error {
	if server.ID() == 0 || apiwrite.ServerIP(server.Record) == "host.docker.internal" {
		return apiwrite.FailMessage(422, "Cloudflare Tunnel cannot be configured on the localhost server.")
	}
	return nil
}

func UpdateTunnel(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, server, settings, err := open(c)
	if err != nil {
		return nil, err
	}
	if err := localhost(server); err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("is_cloudflare_tunnel", "required|boolean")).Extra(in, "is_cloudflare_tunnel")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	return changeTunnel(c, server, settings, in.Boolean("is_cloudflare_tunnel", false), false)
}

// SwitchTunnel is enable() and disable().
func SwitchTunnel(enabled bool) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		server, err := find(c)
		if err != nil {
			return nil, err
		}
		if err := localhost(server); err != nil {
			return nil, err
		}
		settings, err := models.SettingsOf(c.Ctx, server.ID())
		if err != nil {
			return nil, err
		}
		return changeTunnel(c, server, settings, enabled, true)
	}
}

func changeTunnel(c *apiwrite.Call, server *apiwrite.Resource, settings *models.ServerSetting, enabled, action bool) (*apiwrite.Response, error) {
	previous := apiwrite.ServerIP(server.Record)
	warnings := []string{}
	if enabled {
		if apiwrite.TransferredAway(server.Record) {
			return nil, apiwrite.FailMessage(422, "This server is managed by another Coolify instance.")
		}
		if err := models.Update(c.Ctx, settings, apiwrite.M("is_cloudflare_tunnel", true)); err != nil {
			return nil, err
		}
		event, about := "api.server.cloudflare_tunnel.enabled", auditContext(c, server)
		if !action {
			event = "api.server.cloudflare_tunnel.updated"
			about.Set("is_cloudflare_tunnel", true)
		}
		if err := c.Audit(event, about); err != nil {
			return nil, err
		}
	} else if settings.IsCloudflareTunnel || !apiwrite.Blank(phpvalue.OrEmpty(settings.CloudflareTunnelID)) {
		if err := needsDeploy(c, "Disabling the tunnel removes the cloudflared container from the server, so it needs a token with the deploy permission."); err != nil {
			return nil, err
		}
		target, err := remote.LoadServer(c.Ctx, c.Tx, server.ID())
		if err != nil {
			return nil, err
		}
		if err := target.AssertNotTransferredAway(); err != nil {
			return nil, apiwrite.FailMessage(422, err.Error())
		}
		current, err := models.Of[models.Server](server.Record)
		if err != nil {
			return nil, err
		}
		warnings, err = tunnel.Disable(c.Unit, target, current, settings, "api.server.cloudflare_tunnel.disabled")
		if err != nil {
			return nil, err
		}
	}
	fields, err := show(c, server, "cloudflare-tunnel")
	if err != nil {
		return nil, err
	}
	if action {
		message := "Cloudflare Tunnel enabled."
		if !enabled {
			message = "Cloudflare Tunnel disabled."
			if fields.Get("ip") != previous {
				message += " Server IP restored to its previous IP address."
			}
		}
		fields.Set("message", message)
	}
	if !enabled {
		fields.Set("warnings", warnings)
	}
	return apiwrite.JSON(200, fields)
}
