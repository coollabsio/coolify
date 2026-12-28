package servers

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/servers"
	"app/models"
)

var createFields = strings.Fields("name description ip port user private_key_uuid server_role is_build_server instant_validate proxy_type ssh_host_key")

func Create(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(messages(), append(connectionRules("required"), apiwrite.F("ssh_host_key", "string|nullable|max:16384"))...)
	hostKey := hostKeyOf(in, errs)
	if errs.Extra(in, createFields...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	name := in.Get("name")
	if !apiwrite.Bool(name) {
		if name, err = apiwrite.RandomName(); err != nil {
			return nil, err
		}
	}
	user, port := any("root"), any(int64(22))
	if in.Filled("user") {
		user = in.Get("user")
	}
	if in.Get("port") != nil {
		port = in.Get("port")
	}
	if err := roleConflict(in); err != nil {
		return nil, err
	}
	role := "both"
	if in.Filled("server_role") {
		role = in.Text("server_role")
	} else if in.Filled("is_build_server") && in.Boolean("is_build_server", false) {
		role = "build"
	}
	proxyType := "TRAEFIK"
	if apiwrite.Bool(in.Get("proxy_type")) {
		if proxyType = strings.ToUpper(in.Text("proxy_type")); !servers.ValidProxyType(proxyType) {
			return nil, apiwrite.FailMessage(422, "Invalid proxy type.")
		}
	}
	team := c.P.TeamID
	key, err := privateKey(c, in.Text("private_key_uuid"))
	if err != nil {
		return nil, err
	}
	if err := endpointFree(c, in.Text("ip"), apiwrite.Int(port), nil); err != nil {
		return nil, err
	}
	validate := apiwrite.Bool(in.Get("instant_validate"))
	if validate {
		if reply, err := servers.ThrottleValidation(c.Unit, team, in.Text("ip")); reply != nil || err != nil {
			return reply, err
		}
	}
	server, err := c.CreateServerWithinLimit(team, apiwrite.M("name", name, "description", in.Get("description"), "ip", in.Get("ip"),
		"port", port, "user", user, "private_key_id", key.ID, "team_id", team))
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, apiwrite.FailMessage(400, "Server limit reached for your subscription.")
	}
	proxy := apiwrite.ServerProxy(server)
	proxy.Set("type", proxyType)
	proxy.Set("status", "exited")
	if err := server.Set("proxy", proxy); err != nil {
		return nil, err
	}
	if err := c.Save(server); err != nil {
		return nil, err
	}
	if err := updateSettings(c, server.ID(), apiwrite.M("server_role", role, "is_build_server", role == "build")); err != nil {
		return nil, err
	}
	if hostKey != "" {
		settings, err := models.SettingsOf(c.Ctx, server.ID())
		if err != nil {
			return nil, err
		}
		if err := setHostKey(c, settings, hostKey); err != nil {
			return nil, err
		}
	}
	if validate {
		startValidation(c, server.ID())
	}
	if err := c.Audit("api.server.created", apiwrite.M("team_id", team, "server_uuid", server.UUID(), "server_name", server.Get("name"),
		"ip", server.Get("ip"), "server_role", role)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", server.UUID()))
}
