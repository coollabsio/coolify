package webserverops

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/outbound"
	"app/internal/proxy"
	"app/internal/servers"
	"app/internal/serverstate"
	"app/internal/webauth"
	"app/internal/webservers"
)

const proxyErrorPageMax = 1024 * 1024

// proxyPage is ServerProxyController::show().
func proxyPage(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	kind, status := s.ProxyType(), apiwrite.String(s.Proxy.Get("status"))
	applied, saved := s.Proxy.Get("last_applied_settings"), s.Proxy.Get("last_saved_settings")
	warnings, err := proxyWarnings(c, s, nil)
	if err != nil {
		return nil, err
	}
	history, err := proxyHistory(c, s)
	if err != nil {
		return nil, err
	}
	redirect := redirectsUnknownHosts(s.Proxy)
	path := func(route string) string { return serverPath(c, s, "server.proxy."+route) }
	return webservers.Render(c, s, "server.proxy", "Server/Proxy/Show", inertia.P(
		"title", "Proxy Configuration | Coolify",
		"isFunctional", s.Functional(),
		"canUpdate", s.Admin(c),
		"proxy", inertia.P(
			"type", s.Proxy.Get("type"), "status", status, "statusLabel", apiwrite.Headline(status),
			"hasDetectedVersion", !apiwrite.Blank(s.Text("detected_traefik_version")),
			"recommendedCaddyImage", recommendedCaddyImage,
			"isTraefik", kind == proxy.Traefik, "isCaddy", kind == proxy.Caddy, "isSwarm", s.IsSwarm(),
			"changed", apiwrite.Bool(applied) && saved != applied,
			"pending", s.PendingProxyConfiguration(),
			"configurationFilePath", strings.TrimRight(proxy.Path(kind), "/")+"/docker-compose.yml",
			"warnings", warnings,
			"requestsP384", s.RequestsP384(),
			"certificatesUrl", path("certificates"),
		),
		"history", history,
		"form", inertia.P("generateExactLabels", s.Is("generate_exact_labels"), "redirectEnabled", redirect, "redirectUrl", s.Proxy.Get("redirect_url"),
			"unknownHostStatus", unknownHostStatus(s.Proxy), "certificateResolver", s.Settings.Get("traefik_certificate_resolver"),
			"customErrorPage", s.Row.Get("proxy_error_page")),
		"errorPageMaxKb", proxyErrorPageMax/1024,
		"serverName", s.Name,
		"urls", inertia.P("select", path("select"), "switch", path("switch"), "settings", path("settings"), "redirect", path("redirect"),
			"unknownHostStatus", path("unknown-host-status"), "resetErrorPage", path("error-page.reset"), "save", path("save"),
			"configuration", path("configuration"), "resetConfiguration", path("configuration.reset")),
	))
}

func unknownHostStatus(attributes *apiwrite.Map) int64 {
	if apiwrite.Int(attributes.Get("unknown_host_status")) == 404 {
		return 404
	}
	return 503
}

// proxyHistory is ServerProxyController::history(). Only an editor sees the saved versions.
func proxyHistory(c *webauth.Context, s *webservers.Server) (inertia.Props, error) {
	versions := []inertia.Props{}
	if kind := s.ProxyType(); s.Admin(c) && (kind == proxy.Traefik || kind == proxy.Caddy) {
		rows, err := c.App.DB.QueryContext(c, `SELECT v.uuid,v.hash,v.source,v.created_at,COALESCE(u.name,'Coolify') FROM proxy_configuration_versions v
 LEFT JOIN users u ON u.id=v.user_id WHERE v.server_id=$1 ORDER BY v.id DESC`, s.ID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		labels := map[string]string{"ui": "Editor", "api": "API", "reset": "Reset", "restore": "Restore", "system": "Coolify"}
		applied, found := s.Proxy.Get("last_applied_settings"), false
		for rows.Next() {
			var id, hash, source, by string
			var created time.Time
			if err := rows.Scan(&id, &hash, &source, &created, &by); err != nil {
				return nil, err
			}
			if label := labels[source]; label != "" {
				source = label
			}
			isApplied := !found && hash == applied
			found = found || isApplied
			versions = append(versions, inertia.P("uuid", id, "savedAt", created.UTC().Format("2006-01-02 15:04"),
				"savedAtIso", created.UTC().Format("2006-01-02T15:04:05+00:00"), "by", by, "source", source, "hash", hash[:min(8, len(hash))],
				"isCurrent", len(versions) == 0, "isApplied", isApplied))
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	path := func(action string) string {
		return serverPath(c, s, "server.proxy.configuration.versions."+action, "version_uuid", "__uuid__")
	}
	return inertia.P("maxVersions", 20, "versions", versions, "urls", inertia.P("diff", path("diff"), "restore", path("restore"))), nil
}

func reloadPage(c *webauth.Context) (*webauth.Response, error) {
	return toasts(c, nil, inertia.P("reload", true))
}

// proxySelect is ServerProxyController::select(): it stores the type and starts the proxy.
func proxySelect(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	kind := c.Form().Text("proxy_type")
	if !servers.ValidProxyType(kind) {
		return nil, refusal("Invalid proxy type.")
	}
	err := s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		// PHP must serve a start that Go cannot do, and nothing may change before.
		if kind = strings.ToUpper(kind); kind != "NONE" {
			next, err := u.Load("server", "id=$1", s.ID)
			if err != nil {
				return err
			}
			attributes := apiwrite.ServerProxy(next)
			attributes.Set("type", kind)
			if err := next.Set("proxy", attributes); err != nil {
				return err
			}
			p, err := proxy.Open(u, next)
			if err != nil {
				return err
			}
			if err := p.CheckStart(); err != nil {
				return err
			}
		}
		return servers.ChangeProxyWith(u, server, settings, kind, func() error {
			p, err := proxy.Open(u, server)
			if err != nil {
				return err
			}
			if err := u.Commit(); err != nil {
				return err
			}
			return p.Start(false, false)
		})
	})
	if err != nil {
		return nil, err
	}
	return reloadPage(c)
}

// proxySwitch is ServerProxyController::switch(): it forgets the proxy.
func proxySwitch(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	err := s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		if err := server.Fill(apiwrite.M("proxy", nil, "detected_traefik_version", nil, "traefik_outdated_info", nil)); err != nil {
			return err
		}
		return u.Save(server)
	})
	if err != nil {
		return nil, err
	}
	return reloadPage(c)
}

type proxyForm struct {
	labels                bool
	redirect, page        any
	resolver              any
	configuration         string
	validConfigurationSet bool
}

// readProxyForm is ServerProxyController::validated().
func readProxyForm(c *webauth.Context) (f proxyForm, err error) {
	raw := c.Form()
	text := func(name string) any {
		if value, _ := raw.Get(name).(string); value != "" {
			return value
		}
		return nil
	}
	in := apiwrite.Input{Map: apiwrite.M("generateExactLabels", raw.Get("generateExactLabels"), "redirectUrl", text("redirectUrl"),
		"certificateResolver", text("certificateResolver"), "customErrorPage", text("customErrorPage"))}
	errs := in.Validate(nil,
		apiwrite.F("generateExactLabels", "required|boolean"),
		apiwrite.F("redirectUrl", "nullable", safeURL(c)),
		apiwrite.F("certificateResolver", "nullable|string|max:255|regex:/^[A-Za-z0-9_-]+$/"),
		apiwrite.F("customErrorPage", "nullable|string", apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
			if len(apiwrite.String(value)) > proxyErrorPageMax {
				return []string{"The custom error page must not be larger than 1024 KB."}
			}
			return nil
		})),
	)
	if errs.Any() {
		return f, invalidForm{errs}
	}
	f = proxyForm{labels: in.Boolean("generateExactLabels", false), redirect: in.Get("redirectUrl"), page: in.Get("customErrorPage"), resolver: in.Get("certificateResolver")}
	if f.resolver == "0" {
		f.resolver = nil
	}
	if !in.Filled("customErrorPage") {
		f.page = nil
	}
	f.configuration, f.validConfigurationSet = raw.Get("proxySettings").(string)
	return f, nil
}

// safeURL is App\Rules\SafeExternalUrl.
func safeURL(c *webauth.Context) apiwrite.RuleFunc {
	return func(_ *apiwrite.Validation, attribute string, value any) []string {
		text, ok := value.(string)
		if !ok {
			return []string{"The :attribute must be a valid URL."}
		}
		message := c.App.Write.HTTP.Validate(c, outbound.Rule{}, ":attribute", text, c.RouteURL("settings.advanced"))
		if message == "" {
			return nil
		}
		if strings.Contains(message, " points to a local or private address ") {
			message = strings.Replace(message, ":attribute", attribute, 1)
		}
		return []string{message}
	}
}

func auditProxy(u *apiwrite.Unit, server *apiwrite.Record, changed ...string) error {
	if len(changed) == 0 {
		return nil
	}
	return u.Audit("ui.server.proxy.updated", webservers.AuditContext(server, "changed_fields", changed))
}

// proxyFiles gives the dynamic files of the stored server. It commits, because the caller runs SSH commands next.
func proxyFiles(u *apiwrite.Unit, server *apiwrite.Record) (proxy.Files, error) {
	env, err := servers.Env(u)
	if err == nil {
		err = u.Commit()
	}
	if err != nil {
		return proxy.Files{}, err
	}
	state, err := serverstate.Load(u.Ctx, env.DB, server.ID())
	return proxy.Files{Env: env, Server: state}, err
}

func writeDefaultRedirect(u *apiwrite.Unit, server *apiwrite.Record) error {
	files, err := proxyFiles(u, server)
	if err != nil {
		return err
	}
	return files.SetupDefaultRedirect(u.Ctx)
}

// saveProxySettings is UpdateProxySettings::handle().
func saveProxySettings(u *apiwrite.Unit, server, settings *apiwrite.Record, f proxyForm) error {
	resolver := settings.Get("traefik_certificate_resolver")
	if err := settings.Fill(apiwrite.M("generate_exact_labels", f.labels, "traefik_certificate_resolver", f.resolver)); err != nil {
		return err
	}
	changed := settings.ChangedFields()
	if err := u.Save(settings); err != nil {
		return err
	}
	if err := auditProxy(u, server, changed...); err != nil || resolver == f.resolver {
		return err
	}
	// The dashboard route and the catch-all route use the resolver too.
	files, err := proxyFiles(u, server)
	if err != nil {
		return err
	}
	if err := files.SetupDashboard(u.Ctx); err != nil {
		return err
	}
	return files.SetupDefaultRedirect(u.Ctx)
}

func proxySettings(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	f, err := readProxyForm(c)
	if err != nil {
		return nil, err
	}
	err = s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		return saveProxySettings(u, server, settings, f)
	})
	if err != nil {
		return nil, err
	}
	return success(c, "Settings saved.", nil)
}

// redirectsUnknownHosts is data_get($proxy, 'redirect_enabled', true): the attributes of the proxy do not "have" a null.
func redirectsUnknownHosts(attributes *apiwrite.Map) bool {
	value := attributes.Get("redirect_enabled")
	return value == nil || apiwrite.Bool(value)
}

// setProxy changes proxy attributes of the server and saves it.
func setProxy(u *apiwrite.Unit, server *apiwrite.Record, name string, value any) error {
	attributes := apiwrite.ServerProxy(server)
	attributes.Set(name, value)
	if err := server.Set("proxy", attributes); err != nil {
		return err
	}
	return u.Save(server)
}

func proxyRedirect(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("redirectEnabled", "required", "boolean")); errs.Any() {
		return nil, invalidForm{errs}
	}
	enabled := in.Boolean("redirectEnabled", false)
	return saveProxyFile(c, s, "redirect_enabled", enabled, func(attributes *apiwrite.Map) bool {
		return redirectsUnknownHosts(attributes) != enabled
	})
}

func proxyUnknownHostStatus(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("unknownHostStatus", "required", "integer", "in:404,503")); errs.Any() {
		return nil, invalidForm{errs}
	}
	status := apiwrite.Int(in.Get("unknownHostStatus"))
	return saveProxyFile(c, s, "unknown_host_status", status, func(attributes *apiwrite.Map) bool { return unknownHostStatus(attributes) != status })
}

func saveProxyFile(c *webauth.Context, s *webservers.Server, name string, value any, differs func(*apiwrite.Map) bool) (*webauth.Response, error) {
	err := s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		var changed []string
		if differs(apiwrite.ServerProxy(server)) {
			changed = []string{name}
		}
		if err := setProxy(u, server, name, value); err != nil {
			return err
		}
		if err := auditProxy(u, server, changed...); err != nil {
			return err
		}
		return writeDefaultRedirect(u, server)
	})
	if err != nil {
		return nil, err
	}
	return success(c, "Proxy configuration saved.", nil)
}

func proxyResetErrorPage(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	err := s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		if err := server.Set("proxy_error_page", nil); err != nil {
			return err
		}
		if err := u.Save(server); err != nil {
			return err
		}
		return writeDefaultRedirect(u, server)
	})
	if err != nil {
		return nil, err
	}
	return success(c, "Default error page restored.", nil)
}

// saveCompose is SaveProxyConfiguration::run(). Its own checks are validation errors in PHP.
func saveCompose(p *proxy.Proxy, configuration, source string) error {
	err := p.Save(configuration, source)
	var ports *proxy.ConfigurationError
	var name *proxy.InvalidContainerName
	if errors.As(err, &ports) || errors.As(err, &name) {
		errs := apiwrite.NewErrors()
		errs.Add("configuration", err.Error())
		return invalidForm{errs}
	}
	return err
}

// withFile answers with the version warnings of the stored server and the shown file.
func withFile(c *webauth.Context, s *webservers.Server, list []toast, data inertia.Props, file *string) (*webauth.Response, error) {
	s, err := webservers.Load(c, c.App.DB, s.ID)
	if err != nil {
		return nil, err
	}
	warnings, err := proxyWarnings(c, s, file)
	if err != nil {
		return nil, err
	}
	return toasts(c, list, data.With("warnings", warnings))
}

// proxySave is ServerProxyController::save().
func proxySave(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	f, err := readProxyForm(c)
	if err != nil {
		return nil, err
	}
	if !f.validConfigurationSet {
		return webauth.Unported("the proxy form without a Compose file"), nil
	}
	err = s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		p, err := proxy.Open(u, server)
		if err != nil {
			return err
		}
		if err := saveCompose(p, f.configuration, "ui"); err != nil {
			return err
		}
		if err := server.Set("proxy_error_page", f.page); err != nil {
			return err
		}
		if err := setProxy(u, server, "redirect_url", f.redirect); err != nil {
			return err
		}
		if err := saveProxySettings(u, server, settings, f); err != nil {
			return err
		}
		if err := u.Audit("ui.server.proxy.configuration_saved", webservers.AuditContext(server)); err != nil {
			return err
		}
		return writeDefaultRedirect(u, server)
	})
	if err != nil {
		return nil, err
	}
	return withFile(c, s, []toast{{"success", "Proxy configuration saved."}}, nil, &f.configuration)
}

// proxyConfiguration is ServerProxyController::configuration(). A user who cannot edit the server gets no content.
func proxyConfiguration(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if !s.Admin(c) {
		return withFile(c, s, nil, inertia.P("configuration", nil), nil)
	}
	var configuration string
	err = s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		p, err := proxy.Open(u, server)
		if err != nil {
			return err
		}
		if configuration, err = p.Configuration(); err != nil {
			return err
		}
		return clearAppliedBranch(u, s, configuration)
	})
	if err != nil {
		text, ok := messageOf(err)
		if !ok {
			return nil, err
		}
		return withFile(c, s, []toast{{"error", escape(text)}}, inertia.P("configuration", nil), nil)
	}
	return withFile(c, s, nil, inertia.P("configuration", configuration), &configuration)
}

// proxyResetConfiguration is ServerProxyController::resetConfiguration().
func proxyResetConfiguration(c *webauth.Context, s *webservers.Server) (*webauth.Response, error) {
	var configuration string
	err := s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		p, err := proxy.Open(u, server)
		if err != nil {
			return err
		}
		if configuration, err = p.Default(); err != nil {
			return err
		}
		if err := saveCompose(p, configuration, "reset"); err != nil {
			return err
		}
		return u.Audit("ui.server.proxy.configuration_reset", webservers.AuditContext(server))
	})
	if err != nil {
		return nil, err
	}
	return withFile(c, s, []toast{{"success", "Proxy configuration reset to default."}}, inertia.P("configuration", configuration), &configuration)
}

func proxyVersion(c *webauth.Context, u *apiwrite.Unit, s *webservers.Server) (*apiwrite.Record, error) {
	version, err := u.Load("proxy_configuration_version", "server_id=$1 AND uuid=$2", s.ID, c.Params["version_uuid"])
	if err == nil && version == nil {
		err = webauth.Missing("ProxyConfigurationVersion")
	}
	return version, err
}

// proxyVersionDiff is ServerProxyController::versionDiff().
func proxyVersionDiff(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if err := s.Authorize(c); err != nil {
		return nil, err
	}
	var data inertia.Props
	err = c.Write(func(u *apiwrite.Unit) error {
		version, err := proxyVersion(c, u, s)
		if err != nil {
			return err
		}
		created := strings.Replace(apiwrite.String(version.Raw("created_at")), "T", " ", 1)
		data = inertia.P("original", version.Get("configuration"), "modified", savedProxyFile(s),
			"label", created[:min(19, len(created))]+" · "+version.Text("hash")[:min(8, len(version.Text("hash")))])
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, data)
}

// proxyRestoreVersion is ServerProxyController::restoreVersion().
func proxyRestoreVersion(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if err := s.Authorize(c); err != nil {
		return nil, err
	}
	var configuration string
	err = s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		version, err := proxyVersion(c, u, s)
		if err != nil {
			return err
		}
		p, err := proxy.Open(u, server)
		if err != nil {
			return err
		}
		configuration = version.Text("configuration")
		if err := saveCompose(p, configuration, "restore"); err != nil {
			return err
		}
		return u.Audit("ui.server.proxy.configuration_restored", webservers.AuditContext(server, "version_uuid", version.UUID(), "version_hash", version.Text("hash")))
	})
	if abort := (*webauth.Abort)(nil); errors.As(err, &abort) {
		return nil, err
	}
	if err != nil {
		return errorToast(c, err, nil)
	}
	return withFile(c, s, []toast{{"success", "Proxy configuration restored. Restart the proxy to apply it."}}, inertia.P("configuration", configuration), &configuration)
}
