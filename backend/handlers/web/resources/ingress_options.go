package resources

import (
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

// The Ingress options of the Domains page of an application: basic auth, the IP allowlist, compression, path
// prefixes, and the certificate resolver (Sections\Domains\IngressOptionsController).

var ingressBasicAuthFields = []string{
	"isHttpBasicAuthEnabled", "httpBasicAuthUsername", "httpBasicAuthPassword", "httpBasicAuthHashAlgorithm",
	"httpBasicAuthBcryptCost", "httpBasicAuthArgon2idMemoryCost", "httpBasicAuthArgon2idTimeCost",
}

var ingressMessages = apiwrite.Messages{
	"isHttpBasicAuthEnabled.required": "The HTTP Basic Auth setting is required.",
	"isHttpBasicAuthEnabled.boolean":  "The HTTP Basic Auth setting must be true or false.",
}

func ingressRules(fields ...string) []apiwrite.FieldRules {
	f := apiwrite.F
	rules := []apiwrite.FieldRules{
		f("isHttpBasicAuthEnabled", "required|boolean"),
		f("httpBasicAuthUsername", "string|nullable"),
		f("httpBasicAuthPassword", "string|nullable|max:72"),
		f("httpBasicAuthHashAlgorithm", "required|in:bcrypt,argon2id"),
		f("httpBasicAuthBcryptCost", "required|integer|min:4|max:14"),
		f("httpBasicAuthArgon2idMemoryCost", "required|integer|min:8192|max:262144"),
		f("httpBasicAuthArgon2idTimeCost", "required|integer|min:1|max:12"),
		f("ipAllowlist", "nullable|string", apiwrite.IPAllowlist),
	}
	if len(fields) == 0 {
		return rules
	}
	out := make([]apiwrite.FieldRules, 0, len(fields))
	for _, name := range fields {
		for _, rule := range rules {
			if rule.Name == name {
				out = append(out, rule)
				break
			}
		}
	}
	return out
}

func resolverForm(settings *models.ApplicationSetting) (mode string, name any) {
	resolver := phpvalue.OrEmpty(settings.TraefikCertificateResolver)
	switch {
	case apiwrite.Blank(resolver):
		return "server", nil
	case resolver == "none":
		return "none", nil
	default:
		return "custom", resolver
	}
}

// IngressProps is IngressOptionsController::props().
func IngressProps(p *Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	settings, err := p.Settings()
	if err != nil {
		return nil, err
	}
	app, err := p.app()
	if err != nil {
		return nil, err
	}
	mode, name := resolverForm(settings)
	ipAllowlist := any(nil)
	if value := app.Get("ip_allowlist"); apiwrite.Filled(value) {
		ipAllowlist = strings.ReplaceAll(apiwrite.String(value), ",", "\n")
	}
	algorithm := "bcrypt"
	if app.Text("http_basic_auth_hash_algorithm") == "argon2id" && app.Server.SupportsArgon2id() {
		algorithm = "argon2id"
	}
	supports := app.Server.SupportsArgon2id()
	description := "Only supported by the Caddy proxy"
	if supports {
		description = "Memory-hard, more resistant to cracking"
	} else if app.Server.ProxyType == "CADDY" {
		description = "Needs Caddy 2.11 or newer on this server"
	}
	serverResolver := app.Server.CertificateResolver
	if serverResolver == "" {
		serverResolver = "none"
	}
	return inertia.P(
		"canUpdate", update,
		"form", inertia.P(
			"isHttpBasicAuthEnabled", apiwrite.Bool(app.Get("is_http_basic_auth_enabled")),
			"httpBasicAuthUsername", app.Get("http_basic_auth_username"),
			// The password never goes back to the browser.
			"httpBasicAuthPassword", nil,
			"httpBasicAuthHashAlgorithm", algorithm,
			"httpBasicAuthBcryptCost", apiwrite.Int(app.Get("http_basic_auth_bcrypt_cost")),
			"httpBasicAuthArgon2idMemoryCost", apiwrite.Int(app.Get("http_basic_auth_argon2id_memory_cost")),
			"httpBasicAuthArgon2idTimeCost", apiwrite.Int(app.Get("http_basic_auth_argon2id_time_cost")),
			"ipAllowlist", ipAllowlist,
			"isGzipEnabled", settings.IsGzipEnabled,
			"isStripprefixEnabled", settings.IsStripprefixEnabled,
			"certificateResolverMode", mode,
			"certificateResolverName", name),
		"isTraefikProxy", app.Server.ProxyType == "TRAEFIK",
		"serverCertificateResolver", serverResolver,
		"labelsManagedByCoolify", settings.IsContainerLabelReadonlyEnabled,
		"isCompose", app.Text("build_pack") == "dockercompose",
		"supportsArgon2id", supports,
		"argon2idDescription", description,
		"urls", inertia.P(
			"basicAuth", p.Link("domains.ingress.basic-auth"),
			"ipAllowlist", p.Link("domains.ingress.ip-allowlist"),
			"proxyOptions", p.Link("domains.ingress.proxy-options"),
			"certificateResolver", p.Link("domains.ingress.certificate-resolver"))), nil
}

func ingressErrorText(err error) (string, bool) {
	if invalid, ok := errors.AsType[*webauth.Invalid](err); ok {
		return invalid.Summary(), true
	}
	if text, ok := thrown(err); ok {
		return text, true
	}
	if abort, ok := errors.AsType[*webauth.Abort](err); ok && abort.Message != "" {
		return abort.Message, true
	}
	return "", false
}

// ingressAttempt is IngressOptionsController::attempt(): Livewire shows every error of these saves as an error toast.
func ingressAttempt(p *Page, save func() error, message string) (*webauth.Response, error) {
	if err := save(); err != nil {
		if text, ok := ingressErrorText(err); ok {
			_ = p.Unit.Refresh(p.Record)
			return Error(p.Context, phpvalue.EscapeHTML(text))
		}
		return nil, err
	}
	return Toasts(p.Context, inertia.P("saved", true), Toast{"success", "Success", message})
}

// SaveIngressBasicAuth is IngressOptionsController::saveBasicAuth().
func SaveIngressBasicAuth(p *Page) (*webauth.Response, error) {
	return ingressAttempt(p, func() error {
		in := p.Form()
		values := apiwrite.M()
		for _, field := range ingressBasicAuthFields {
			values.Set(field, in.Get(field))
		}
		password := in.Get("password")
		values.Set("httpBasicAuthPassword", password)
		if errs := (apiwrite.Input{Map: values}).Validate(ingressMessages, ingressRules(ingressBasicAuthFields...)...); errs.Any() {
			return webauth.Errors(errs)
		}
		app, err := p.app()
		if err != nil {
			return err
		}
		algorithm := apiwrite.String(values.Get("httpBasicAuthHashAlgorithm"))
		if algorithm == "argon2id" && !app.Server.SupportsArgon2id() {
			return webauth.Refusal("Argon2id needs a server that runs the Caddy proxy, version 2.11 or newer.")
		}
		if password == nil {
			// The browser never sends the saved password back, so an empty field keeps it.
			password = app.Get("http_basic_auth_password")
		}
		if err := p.set(p.Record,
			"is_http_basic_auth_enabled", apiwrite.Bool(values.Get("isHttpBasicAuthEnabled")),
			"http_basic_auth_username", values.Get("httpBasicAuthUsername"),
			"http_basic_auth_password", password,
			"http_basic_auth_hash_algorithm", algorithm,
			"http_basic_auth_bcrypt_cost", apiwrite.Int(values.Get("httpBasicAuthBcryptCost")),
			"http_basic_auth_argon2id_memory_cost", apiwrite.Int(values.Get("httpBasicAuthArgon2idMemoryCost")),
			"http_basic_auth_argon2id_time_cost", apiwrite.Int(values.Get("httpBasicAuthArgon2idTimeCost"))); err != nil {
			return err
		}
		if err := p.save(p.Record); err != nil {
			return err
		}
		return p.resetLabels()
	}, "Settings saved.")
}

// SaveIngressIPAllowlist is IngressOptionsController::saveIpAllowlist().
func SaveIngressIPAllowlist(p *Page) (*webauth.Response, error) {
	return ingressAttempt(p, func() error {
		in := p.Form()
		values := apiwrite.M("ipAllowlist", in.Get("ipAllowlist"))
		if errs := (apiwrite.Input{Map: values}).Validate(ingressMessages, ingressRules("ipAllowlist")...); errs.Any() {
			return webauth.Errors(errs)
		}
		if err := p.set(p.Record, "ip_allowlist", values.Get("ipAllowlist")); err != nil {
			return err
		}
		if err := p.save(p.Record); err != nil {
			return err
		}
		return p.resetLabels()
	}, "Settings saved.")
}

// SaveIngressProxyOptions is IngressOptionsController::saveProxyOptions().
func SaveIngressProxyOptions(p *Page) (*webauth.Response, error) {
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("isGzipEnabled", "required|boolean"), apiwrite.F("isStripprefixEnabled", "required|boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	gzip, strip := in.Boolean("isGzipEnabled", false), in.Boolean("isStripprefixEnabled", false)
	return ingressAttempt(p, func() error {
		settings, err := p.freshSettings()
		if err != nil {
			return err
		}
		rec, err := models.Record(p.Unit.Ctx, settings)
		if err != nil {
			return err
		}
		if err := p.set(rec, "is_gzip_enabled", gzip, "is_stripprefix_enabled", strip); err != nil {
			return err
		}
		changed := rec.ChangedFields()
		if err := p.saveSettings(rec, changed); err != nil {
			return err
		}
		if len(changed) == 0 {
			return nil
		}
		if p.Record.Text("build_pack") == "dockercompose" {
			if settings.IsRawComposeDeploymentEnabled {
				err = p.prepareRawCompose()
			} else {
				_, err = p.parseCompose()
			}
			if err != nil {
				return err
			}
		}
		return p.resetLabels()
	}, "Settings saved.")
}

// SaveIngressCertificateResolver is IngressOptionsController::saveCertificateResolver().
func SaveIngressCertificateResolver(p *Page) (*webauth.Response, error) {
	in := p.Form()
	values := apiwrite.M("certificateResolverMode", in.Get("certificateResolverMode"), "certificateResolverName", in.Get("certificateResolverName"))
	mode := apiwrite.String(values.Get("certificateResolverMode"))
	rules := []apiwrite.FieldRules{apiwrite.F("certificateResolverMode", "required|in:server,none,custom")}
	if mode == "custom" {
		rules = append(rules, apiwrite.F("certificateResolverName", "required|string|max:255", `regex:/^[A-Za-z0-9_-]+$/`, "not_in:none"))
	}
	if errs := (apiwrite.Input{Map: values}).Validate(apiwrite.Messages{
		"certificateResolverName.regex":    "The resolver name may only contain letters, numbers, hyphens, and underscores.",
		"certificateResolverName.not_in":   `Choose "None" instead of a custom resolver named "none".`,
		"certificateResolverName.required": "The resolver name field is required.",
		"certificateResolverName.string":   "The resolver name field must be a string.",
		"certificateResolverName.max":      "The resolver name field must not be greater than 255 characters.",
	}, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	return ingressAttempt(p, func() error {
		stored := any(nil)
		switch mode {
		case "none":
			stored = "none"
		case "custom":
			stored = values.Get("certificateResolverName")
		}
		settings, err := p.Settings()
		if err != nil {
			return err
		}
		changed := phpvalue.Nullable(settings.TraefikCertificateResolver) != stored
		if err := p.saveAdvancedSettings("traefik_certificate_resolver", stored); err != nil {
			return err
		}
		if changed {
			return p.resetLabels()
		}
		return nil
	}, "Certificate resolver saved.")
}
