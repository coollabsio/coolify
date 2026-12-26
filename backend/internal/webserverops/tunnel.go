package webserverops

import (
	"errors"
	"slices"

	"app/handlers/web/security"
	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/integrationtokens"
	"app/internal/phpserialize"
	"app/internal/webauth"
	"app/internal/webservers"
)

// conflictKey is the session key of a DNS record that blocks the hostname of the tunnel. The browser cannot choose the
// record to replace.
func conflictKey(s *webservers.Server) string { return "cloudflare-tunnel-dns-conflict." + s.UUID }

// tunnelTokens lists the Cloudflare tokens of the team of the server that can manage tunnels.
func tunnelTokens(u *apiwrite.Unit, s *webservers.Server) ([]*apiwrite.Record, error) {
	tokens, err := u.List("integration_token", "name", "team_id=$1 AND provider='cloudflare'", s.TeamID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(tokens, func(token *apiwrite.Record) bool {
		capabilities, _ := token.Get("capabilities").([]any)
		return !slices.Contains(capabilities, any("tunnel"))
	}), nil
}

func tunnelPage(c *webauth.Context) (*webauth.Response, error) {
	return renderTunnel(c, nil, c.R.Header.Get("X-Inertia-Partial-Component") != "")
}

// renderTunnel is ServerCloudflareTunnelController::show(). A new visit of the page forgets the DNS conflict.
func renderTunnel(c *webauth.Context, errs inertia.Props, keepConflict bool) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if s.IsLocalhost() {
		return c.Redirect(c.Path("server.show", "server_uuid", c.Params["server_uuid"])), nil
	}
	conflict := c.Session.Get(conflictKey(s))
	if !keepConflict {
		c.Session.Forget(conflictKey(s))
	}
	var shown any
	if conflict.Kind() == phpserialize.Array {
		hostname, _ := conflict.Get("hostname").Str()
		current, _ := conflict.Get("current").Str()
		shown = inertia.P("hostname", hostname, "current", current)
	}
	options, connected := []inertia.Props{}, false
	if err := c.Write(func(u *apiwrite.Unit) error {
		tokens, err := tunnelTokens(u, s)
		if err != nil {
			return err
		}
		for _, token := range tokens {
			options = append(options, inertia.P("value", token.ID(), "label", token.Get("name")))
		}
		connected, err = u.Exists("integration_tokens WHERE team_id=$1 AND provider='cloudflare'", s.TeamID)
		return err
	}); err != nil {
		return nil, err
	}
	var managed any
	if !apiwrite.Blank(s.Settings.Get("cloudflare_tunnel_id")) {
		managed = tunnelName(s.UUID)
	}
	path := func(action string) string { return serverPath(c, s, "server.cloudflare-tunnel."+action) }
	props := inertia.P("title", titled(s, "Cloudflare Tunnel"), "isFunctional", s.Functional(), "canUpdate", s.Admin(c), "canCreateToken", c.Team.Admin(),
		"tunnel", inertia.P("enabled", s.Is("is_cloudflare_tunnel"), "managedTunnelName", managed, "hasPreviousIp", !apiwrite.Blank(s.Row.Get("ip_previous")), "port", s.Row.Get("port")),
		"tunnelTokens", options, "hasCloudflareTokens", connected, "dnsConflict", shown,
		"tokenCreate", inertia.P("url", path("tokens"), "teamId", c.Team.ID,
			"cloudflareTemplateUrls", inertia.P("dns", integrationtokens.CloudflareTemplate(false), "tunnel", integrationtokens.CloudflareTemplate(true))),
		"urls", inertia.P("manual", path("manual"), "disable", path("disable"), "update", path("update"), "automated", path("automated"), "api", path("api"),
			"replaceDns", path("replace-dns"), "integrationTokens", c.Path("security.integration-tokens")))
	if len(errs) > 0 {
		props = props.With("errors", errs)
	}
	return webservers.Render(c, s, "server.cloudflare-tunnel", "Server/CloudflareTunnel", props)
}

// tunnelToken creates an integration token in the dialog of the page.
func tunnelToken(c *webauth.Context) (*webauth.Response, error) {
	return security.CreateIntegrationToken(c, func(errs inertia.Props) (*webauth.Response, error) {
		c.RenderAs(c.Path("server.cloudflare-tunnel", "server_uuid", c.Params["server_uuid"]))
		return renderTunnel(c, errs, true)
	})
}

// tunnelManual saves that the user configured the tunnel.
func tunnelManual(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	if err := s.Server.AssertNotTransferredAway(); err != nil {
		return nil, err
	}
	if err := s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		settings.Set("is_cloudflare_tunnel", true)
		if err := u.Save(settings); err != nil {
			return err
		}
		return u.Audit("ui.server.cloudflare_tunnel.enabled", webservers.AuditContext(server))
	}); err != nil {
		return nil, err
	}
	return success(c, "Cloudflare Tunnel enabled.", nil)
}

// tunnelDisable is DisableCloudflareTunnel.
func tunnelDisable(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	if err := s.Server.AssertNotTransferredAway(); err != nil {
		return nil, err
	}
	list := []toast{}
	if err := s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		if !apiwrite.Blank(settings.Raw("cloudflare_tunnel_id")) {
			warnings, err := tearDown(u, s, server, settings)
			if err != nil {
				return err
			}
			for _, warning := range warnings {
				list = append(list, toast{"warning", warning})
			}
			// The SSH session can save the host key of the server, which the change below forgets.
			if settings, err = u.Load("server_setting", "server_id=$1", s.ID); err != nil {
				return err
			}
		} else if _, err := activity.Start(u, s.Server.Server, []string{"docker rm -f coolify-cloudflared"}, activity.Options{Untyped: true, TypeUUID: "10"}); err != nil {
			// PHP passes the arguments of another function here, so its job refuses the activity.
			return err
		}
		settings.Set("is_cloudflare_tunnel", false)
		if err := u.Save(settings); err != nil {
			return err
		}
		if err := u.Audit("ui.server.cloudflare_tunnel.disabled", webservers.AuditContext(server)); err != nil {
			return err
		}
		previous := server.Text("ip_previous")
		if !apiwrite.Bool(previous) {
			list = append(list, toast{"warning", "Cloudflare Tunnel disabled. Action required: Update the server IP address to its real IP address in the Advanced settings."})
			return nil
		}
		server.Set("ip", previous)
		list = append(list, toast{"success", "Cloudflare Tunnel disabled.<br><br>Manually updated the server IP address to its previous IP address."})
		return u.Save(server)
	}); err != nil {
		return nil, err
	}
	return toasts(c, list, nil)
}

// tunnelAutomated uses the token of an existing tunnel.
func tunnelAutomated(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	if err := s.Server.AssertNotTransferredAway(); err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("cloudflare_token", "required", "string"), apiwrite.F("ssh_domain", "required", "string")); errs.Any() {
		return nil, invalidForm{errs}
	}
	hostname := normalizeDomain(in.Text("ssh_domain"))
	var id int64
	if err := s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) (err error) {
		if id, err = configureCloudflared(u, s.Server.Server, in.Text("cloudflare_token"), hostname); err != nil {
			return err
		}
		return u.Audit("ui.server.cloudflare_tunnel.configuration_started", webservers.AuditContext(server, "ssh_domain", hostname))
	}); err != nil {
		return nil, err
	}
	return toasts(c, nil, inertia.P("activityId", id, "ssh_domain", hostname))
}

func tunnelUpdate(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	var id int64
	if err := c.Write(func(u *apiwrite.Unit) (err error) {
		if id, err = updateCloudflared(u, s.Server.Server); err != nil {
			return err
		}
		return u.Audit("ui.server.cloudflare_tunnel.update_started", apiwrite.M("team_id", s.TeamID, "server_uuid", s.UUID, "server_name", s.Name))
	}); err != nil {
		return nil, err
	}
	return toasts(c, nil, inertia.P("activityId", id))
}

// tunnelAPI creates the tunnel with a Cloudflare token.
func tunnelAPI(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	text, _ := in.Get("api_ssh_domain").(string)
	hostname := normalizeDomain(text)
	data := inertia.P("api_ssh_domain", hostname)
	form := apiwrite.Input{Map: apiwrite.M("cloudflare_integration_token_id", in.Get("cloudflare_integration_token_id"), "api_ssh_domain", hostname)}
	if errs := form.Validate(apiwrite.Messages{"attributes.cloudflare_integration_token_id": "Cloudflare token", "attributes.api_ssh_domain": "SSH hostname"},
		apiwrite.F("cloudflare_integration_token_id", "required", "integer"),
		apiwrite.F("api_ssh_domain", "required", "string", apiwrite.RuleFunc(apiwrite.ValidHostname))); errs.Any() {
		return toasts(c, nil, data.With("errors", firstMessages(errs)))
	}
	id := apiwrite.Int(form.Get("cloudflare_integration_token_id"))
	return setUpTunnel(c, s, id, hostname, data, nil, func() (*webauth.Response, error) {
		return toasts(c, nil, data.With("errors", inertia.P("cloudflare_integration_token_id", "Select a Cloudflare token of this server team with the Cloudflare Tunnel capability.")))
	})
}

// tunnelReplaceDNS replaces the DNS record that the last setup found.
func tunnelReplaceDNS(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	gone := func() (*webauth.Response, error) {
		return toasts(c, []toast{{"error", "The DNS conflict is no longer available. Set up the tunnel again."}}, inertia.P("dnsConflict", nil))
	}
	conflict := c.Session.Pull(conflictKey(s))
	if conflict.Kind() != phpserialize.Array {
		return gone()
	}
	id, _ := conflict.Get("token_id").Integer()
	hostname, _ := conflict.Get("hostname").Str()
	record, _ := conflict.Get("record_id").Str()
	current, _ := conflict.Get("current").Str()
	return setUpTunnel(c, s, id, hostname, nil, &confirmedConflict{record, current}, gone)
}

// setUpTunnel is startApiSetup(). missing answers when the token is not one of tunnelTokens().
func setUpTunnel(c *webauth.Context, s *webservers.Server, tokenID int64, hostname string, data inertia.Props, confirmed *confirmedConflict, missing func() (*webauth.Response, error)) (*webauth.Response, error) {
	var id int64
	found := false
	err := s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		tokens, err := tunnelTokens(u, s)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(tokens, func(token *apiwrite.Record) bool { return token.ID() == tokenID })
		if i < 0 {
			return nil
		}
		found = true
		c.Session.Forget(conflictKey(s))
		if id, err = (tunnels{u, tokens[i]}).setUp(s, server, settings, hostname, confirmed); err != nil {
			return err
		}
		return u.Audit("ui.server.cloudflare_tunnel.api_configuration_started", webservers.AuditContext(server, "ssh_domain", hostname, "integration_token_uuid", tokens[i].UUID()))
	})
	if err == nil && !found {
		return missing()
	}
	if conflict := asConflict(err); conflict != nil {
		c.Session.Put(conflictKey(s), map[string]any{"record_id": conflict.RecordID, "current": conflict.Current, "hostname": hostname, "token_id": tokenID})
		return toasts(c, nil, data.With("dnsConflict", inertia.P("hostname", hostname, "current", conflict.Current)))
	}
	data = data.With("dnsConflict", nil)
	switch {
	case errors.Is(err, dns.ErrBusy):
		return toasts(c, []toast{{"error", escape("Another DNS change for " + hostname + " is in progress. Try again in a few seconds.")}}, data)
	case err != nil:
		return errorToast(c, err, data)
	}
	return toasts(c, nil, data.With("activityId", id))
}
