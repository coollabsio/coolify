package servers

import (
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/servers"
	"app/models"
)

func Validate(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	server, err := c.FindRouted("server")
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("update", server); err != nil {
		return nil, err
	}
	if apiwrite.TransferredAway(server.Record) {
		return nil, apiwrite.FailMessage(422, "This server was transferred to another Coolify instance and cannot be revalidated here.")
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("install", "boolean")); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	install := in.Boolean("install", false)
	if install {
		if err := needsDeploy(c, "Installing the server runs commands on it and starts the proxy, so it needs a token with the deploy permission."); err != nil {
			return nil, err
		}
	}
	if reply, err := servers.ThrottleValidation(c.Unit, c.P.TeamID, apiwrite.ServerIP(server.Record)); reply != nil || err != nil {
		return reply, err
	}
	message := "Validation started."
	if install {
		c.Dispatch(handoff.Job{Class: `App\Jobs\ValidateAndInstallServerJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
		message = "Validation and installation started."
	} else {
		startValidation(c, server.ID())
	}
	if err := c.Audit("api.server.validated", apiwrite.M("team_id", c.P.TeamID, "server_uuid", server.UUID(), "server_name", server.Get("name"), "install", install)); err != nil {
		return nil, err
	}
	return apiwrite.Message(201, message)
}

func RestorePreviousIP(c *apiwrite.Call) (*apiwrite.Response, error) {
	server, err := c.FindRouted("server")
	if err != nil {
		return nil, err
	}
	if err = c.Authorize("update", server); err != nil {
		return nil, err
	}
	if reply, err := servers.RestorePreviousIP(c.Unit, server.Record, true); reply != nil || err != nil {
		return reply, err
	}
	startValidation(c, server.ID())
	if err := c.Audit("api.server.previous_ip_restored", apiwrite.M("team_id", c.P.TeamID, "server_uuid", server.UUID(), "server_name", server.Get("name"))); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Previous IP address restored. Validation started.")
}

func ResetHostKey(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	server, err := c.FindRouted("server")
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("update", server); err != nil {
		return nil, err
	}
	if apiwrite.TransferredAway(server.Record) {
		return nil, apiwrite.FailMessage(422, "This server was transferred to another Coolify instance.")
	}
	// The reset ends with a connection check, which logs in to the server like a validation.
	if reply, err := servers.ThrottleValidation(c.Unit, c.P.TeamID, apiwrite.ServerIP(server.Record)); reply != nil || err != nil {
		return reply, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("ssh_host_key", "string|nullable|max:16384"))
	key := hostKeyOf(in, errs)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	settings, err := models.SettingsOf(c.Ctx, server.ID())
	if err != nil {
		return nil, err
	}
	previous := apiwrite.HostKeyFingerprints(phpvalue.OrEmpty(settings.SSHHostKey))
	changes := apiwrite.M("ssh_host_key", nil, "ssh_host_key_source", nil, "ssh_host_key_trusted_at", nil, "ssh_host_key_pending", nil)
	if key != "" {
		changes.Set("ssh_host_key", key)
		changes.Set("ssh_host_key_source", "manual")
		changes.Set("ssh_host_key_trusted_at", c.Now())
	}
	if err := models.Update(c.Ctx, settings, changes); err != nil {
		return nil, err
	}
	c.StopMaster(server.ID())
	c.Dispatch(handoff.Job{Class: `App\Jobs\ServerConnectionCheckJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
	fingerprints := apiwrite.HostKeyFingerprints(key)
	if err := c.Audit("api.server.ssh_host_key.reset", apiwrite.M("team_id", c.P.TeamID, "server_uuid", server.UUID(), "server_name", server.Get("name"),
		"previous_fingerprints", previous, "fingerprints", fingerprints)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Host key reset.", "ssh_host_key_fingerprints", fingerprints))
}
