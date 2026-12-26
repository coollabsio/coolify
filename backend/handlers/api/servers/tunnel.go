package servers

import "app/internal/apiwrite"

// localhost refuses a tunnel for the server that runs Coolify.
func localhost(server *apiwrite.Resource) error {
	if server.ID() == 0 || apiwrite.ServerIP(server.Record) == "host.docker.internal" {
		return apiwrite.FailMessage(422, "Cloudflare Tunnel cannot be configured on the localhost server.")
	}
	return nil
}

// setTunnel returns true when it restored the address that the server had before the tunnel.
func setTunnel(c *apiwrite.Call, server *apiwrite.Resource, settings *apiwrite.Record, enabled bool) (restored bool, err error) {
	if err := settings.Set("is_cloudflare_tunnel", enabled); err != nil {
		return false, err
	}
	if err := c.Save(settings); err != nil || enabled {
		return false, err
	}
	previous := server.Get("ip_previous")
	if !apiwrite.Bool(previous) {
		return false, nil
	}
	if err := server.Set("ip", previous); err != nil {
		return false, err
	}
	return true, c.Save(server.Record)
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
	enabled := in.Boolean("is_cloudflare_tunnel", false)
	if _, err := setTunnel(c, server, settings, enabled); err != nil {
		return nil, err
	}
	if err := c.Audit("api.server.cloudflare_tunnel.updated", auditContext(c, server, "is_cloudflare_tunnel", enabled)); err != nil {
		return nil, err
	}
	return reply(c, server, "cloudflare-tunnel")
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
		settings, err := c.ServerSettings(server.ID())
		if err != nil {
			return nil, err
		}
		restored, err := setTunnel(c, server, settings, enabled)
		if err != nil {
			return nil, err
		}
		event, message := "api.server.cloudflare_tunnel.enabled", "Cloudflare Tunnel enabled."
		if !enabled {
			event, message = "api.server.cloudflare_tunnel.disabled", "Cloudflare Tunnel disabled. Action required: Update the server IP address to its real IP address if needed."
		}
		if restored {
			message = "Cloudflare Tunnel disabled. Server IP restored to its previous IP address."
		}
		if err := c.Audit(event, auditContext(c, server)); err != nil {
			return nil, err
		}
		fields, err := show(c, server, "cloudflare-tunnel")
		if err != nil {
			return nil, err
		}
		fields.Set("message", message)
		return apiwrite.JSON(200, fields)
	}
}
