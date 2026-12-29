package servers

import (
	"encoding/base64"
	"regexp"
	"slices"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/cryptreader"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/jobs/ops"
	"app/internal/phpvalue"
	"app/internal/proxy"
	"app/internal/traffic"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

const (
	recommendedCaddyImage = "lucaslorentz/caddy-docker-proxy:2.13-alpine"
	caddyRedeployNote     = "Caddy logs a resource only after you redeploy it."
)

var caddyImage = regexp.MustCompile(`(?:^|/)caddy-docker-proxy:(\d+)\.(\d+)`)

// analyticsFields are the fields of UpdateTrafficAnalyticsSettings and their columns, in the order of the audit entry.
var analyticsFields = []struct{ name, column string }{
	{"trafficTopn", "traffic_topn"}, {"trafficSampleThreshold", "traffic_sample_threshold"}, {"trafficRetention1hDays", "traffic_retention_1h_days"},
	{"trafficRetention1dDays", "traffic_retention_1d_days"}, {"isGeoipEnabled", "is_geoip_enabled"}, {"geoipRefreshDays", "geoip_refresh_days"},
	{"geoipMaxmindLicenseKey", "geoip_maxmind_license_key"}, {"trafficIpMode", "traffic_ip_mode"},
}

// trafficUnsupported is trafficAnalyticsUnsupportedReason(), or "".
func (s *Server) trafficUnsupported() string {
	if s.IsSwarm() || s.IsBuild() {
		return "Traffic analytics is not supported on Swarm/Build servers."
	}
	if kind := s.ProxyType(); kind != proxy.Traefik && kind != proxy.Caddy {
		return "Traffic analytics needs the Traefik or Caddy proxy."
	}
	return ""
}

// outdatedCaddyImage is outdatedCaddyProxyImage(): the saved image when it is older than 2.9, or "".
func (s *Server) outdatedCaddyImage() string {
	if s.ProxyType() != proxy.Caddy {
		return ""
	}
	document, err := yaml.Parse(apiwrite.String(s.Proxy.Get("last_saved_proxy_configuration")), yaml.DefaultMaxAliases)
	if err != nil {
		return ""
	}
	for _, key := range []string{"services", "caddy", "image"} {
		array, _ := document.(*php.Array)
		if array == nil {
			return ""
		}
		document = array.Get(key)
	}
	image, _ := document.(string)
	version := caddyImage.FindStringSubmatch(image)
	if version == nil {
		return ""
	}
	major, _ := strconv.Atoi(version[1])
	minor, _ := strconv.Atoi(version[2])
	if major > 2 || major == 2 && minor >= 9 {
		return ""
	}
	return image
}

// analyticsForm has the saved values of the settings. Only a user who can update the server gets it: it has the
// license key of MaxMind.
func (s *Server) analyticsForm(c *webauth.Context) (form inertia.Props, err error) {
	for _, field := range analyticsFields {
		value := s.Settings.Get(field.column)
		switch field.column {
		case "is_geoip_enabled":
			value = s.Is(field.column)
		case "geoip_maxmind_license_key":
			if sealed := s.Setting(field.column); sealed != "" {
				if value, err = cryptreader.String(c.App.Crypt, sealed); err != nil {
					return nil, err
				}
			}
		case "traffic_ip_mode":
			if value == nil {
				value = "full"
			}
		}
		form = form.With(field.name, value)
	}
	return form, nil
}

// Analytics is ServerAnalyticsController::show().
func Analytics(c *webauth.Context) (*webauth.Response, error) { return analyticsPage(c, nil) }

func analyticsPage(c *webauth.Context, form inertia.Props) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	enabled := s.Is("is_traffic_analytics_enabled")
	var settings any
	if s.Admin(c) {
		if form == nil {
			if form, err = s.analyticsForm(c); err != nil {
				return nil, err
			}
		}
		var note any
		if s.ProxyType() == proxy.Caddy {
			note = caddyRedeployNote
		}
		settings = inertia.P("enabled", enabled, "unsupportedReason", phpvalue.OrNil(s.trafficUnsupported()), "caddyRedeployNote", note,
			"outdatedCaddyImage", phpvalue.OrNil(s.outdatedCaddyImage()), "recommendedCaddyImage", recommendedCaddyImage, "form", form,
			"urls", inertia.P("save", c.Path("server.analytics.save", "server_uuid", s.UUID), "toggle", c.Path("server.analytics.toggle", "server_uuid", s.UUID)))
	}
	load := func() (any, error) {
		env, err := webaction.Environment(c)
		if err != nil {
			return nil, err
		}
		return traffic.State(c, env, s.UUID)
	}
	// The requests to Sentinel load after the page.
	var traffic any = inertia.Defer(load)
	if !enabled {
		if traffic, err = load(); err != nil {
			return nil, err
		}
	}
	return Render(c, s, "server.analytics", "Server/Analytics", inertia.P("title", title(s, "Analytics"), "settings", settings,
		"trafficEnabled", enabled, "dataUrl", c.Path("analytics.data"), "analytics", traffic))
}

// AnalyticsSave is ServerAnalyticsController::save().
func AnalyticsSave(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	var names, columns []string
	for _, field := range analyticsFields {
		names, columns = append(names, field.name), append(columns, field.column)
	}
	in := pick(c, names)
	in.Set("isGeoipEnabled", c.Form().Boolean("isGeoipEnabled", false))
	err = s.Change(c, func(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting) error {
		if err := s.Authorize(c); err != nil {
			return err
		}
		if err := webaction.Validate(in, nil, apiwrite.F("trafficTopn", "required", "integer", "min:1", "max:1000"),
			apiwrite.F("trafficSampleThreshold", "required", "integer", "min:0"), apiwrite.F("trafficRetention1hDays", "required", "integer", "min:1", "max:365"),
			apiwrite.F("trafficRetention1dDays", "required", "integer", "min:1", "max:3650"), apiwrite.F("geoipRefreshDays", "required", "integer", "min:1"),
			apiwrite.F("geoipMaxmindLicenseKey", "nullable", "string", "max:255"), apiwrite.F("trafficIpMode", "required", "string", "in:full,anonymized,off")); err != nil {
			return err
		}
		values := apiwrite.M()
		for _, field := range analyticsFields {
			values.Set(field.column, in.Get(field.name))
		}
		if err := models.Update(u.Ctx, settings, values); err != nil {
			return err
		}
		return u.Audit("ui.server.traffic_analytics.updated", AuditContext(server, "changed_fields", columns))
	})
	form := props(in)
	if err == nil {
		form = nil
		webshell.FlashToast(c, webshell.HtmlToast("success", "Traffic analytics settings updated. Restarting Sentinel."))
	} else if !flashFailure(c, err) {
		return nil, err
	}
	RenderAs(c, s, "server.analytics")
	return analyticsPage(c, form)
}

// AnalyticsToggle is ServerAnalyticsController::toggle(): UpdateTrafficAnalyticsSettings::toggle() and
// ConfigureTrafficAnalytics. The proxy file is saved before the setting, so a failure leaves both unchanged.
func AnalyticsToggle(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	enable := !s.Is("is_traffic_analytics_enabled")
	message, err := s.toggleAnalytics(c, enable)
	if err == nil {
		event := "ui.server.traffic_analytics.disabled"
		if enable {
			event = "ui.server.traffic_analytics.enabled"
		}
		err = s.Change(c, func(u *apiwrite.Unit, server *models.Server, _ *models.ServerSetting) error {
			return u.Audit(event, AuditContext(server))
		})
	}
	if err == nil {
		webshell.FlashToast(c, webshell.HtmlToast("success", message))
	} else if !flashFailure(c, err) {
		return nil, err
	}
	RenderAs(c, s, "server.analytics")
	return analyticsPage(c, nil)
}

func (s *Server) toggleAnalytics(c *webauth.Context, enable bool) (message string, err error) {
	if err := s.Authorize(c); err != nil {
		return "", err
	}
	if reason := s.trafficUnsupported(); enable && reason != "" {
		return "", webauth.Refusal(reason)
	}
	kind := s.ProxyType()
	hasProxy := kind == proxy.Traefik || kind == proxy.Caddy
	startSentinel := enable || s.Is("is_sentinel_enabled")
	message = "Traffic analytics disabled."
	if enable {
		message = "Traffic analytics enabled."
	}
	err = s.Change(c, func(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting) error {
		if hasProxy {
			p, err := proxy.Open(u, server)
			if err != nil {
				return err
			}
			if err := p.SaveAnalytics(enable); err != nil {
				return webauth.Keep(err)
			}
		}
		if err := models.Update(u.Ctx, settings, apiwrite.M("is_traffic_analytics_enabled", enable)); err != nil {
			return err
		}
		if kind == proxy.Caddy {
			if err := s.renewLabels(u); err != nil {
				return err
			}
		}
		if !hasProxy {
			return nil
		}
		// A proxy that the user stopped stays stopped. Its next start uses the saved file.
		state, err := models.ServerProxy(u.Ctx, server)
		if err != nil {
			return err
		}
		if apiwrite.Bool(state.Get("force_stop")) || slices.Contains([]any{"exited", "stopped", "stopping", "dead"}, state.Get("status")) {
			message += " The proxy is stopped, so the new configuration applies the next time you start it."
			return nil
		}
		message += " Restarting proxy and Sentinel."
		u.Dispatch(handoff.Job{Class: `App\Jobs\RestartProxyJob`, Args: modelArgs(s.ID)})
		return nil
	})
	if err != nil {
		return "", err
	}
	if enable && kind == proxy.Caddy {
		message += " " + caddyRedeployNote
	}
	if !startSentinel {
		return message, nil
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return "", err
	}
	return message, ops.StartSentinel(c, dependencies(c), env, s.ID, true)
}

// renewLabels gives each application of the server with labels from Coolify new labels. Caddy logs a site only when its
// labels have the log directives, and a deployment uses the stored labels.
func (s *Server) renewLabels(u *apiwrite.Unit) error {
	server, err := application.LoadServer(u, s.ID)
	if err != nil {
		return err
	}
	for _, kind := range []string{"standalone_docker", "swarm_docker"} {
		destinations, err := u.List(kind, "id", "server_id=$1", s.ID)
		if err != nil {
			return err
		}
		for _, destination := range destinations {
			apps, err := u.List("application", "id", "destination_type=$1 AND destination_id=$2 AND deleted_at IS NULL", apiwrite.ModelOf(kind).Class, destination.ID())
			if err != nil {
				return err
			}
			for _, app := range apps {
				settings, err := u.Load("application_setting", "application_id=$1", app.ID())
				if err != nil {
					return err
				}
				if settings == nil || !apiwrite.Bool(settings.Get("is_container_label_readonly_enabled")) {
					continue
				}
				labels, err := application.Join(u, app, settings, destination, server).Labels()
				if err != nil {
					return err
				}
				if err := app.Set("custom_labels", base64.StdEncoding.EncodeToString([]byte(labels))); err != nil {
					return err
				}
				if err := u.Save(app); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
