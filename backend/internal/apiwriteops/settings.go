// Package apiwriteops ports the write routes that operate the services on a
// server: the proxy, Sentinel, log drains, the tunnel, cleanup and registries.
package apiwriteops

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apidestinations"
	"app/internal/apiservers"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/logdrain"
	"app/internal/remote"
	"app/internal/schedule"
	"app/internal/serverstate"
)

func find(c *apiwrite.Call) (*apiwrite.Resource, error) {
	server, err := c.Find("server", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	return server, c.Authorize("update", server)
}

// open reads the body and then the server with its settings, in the order of the PHP controllers.
func open(c *apiwrite.Call) (in apiwrite.Input, server *apiwrite.Resource, settings *apiwrite.Record, err error) {
	if in, err = c.Body(); err != nil {
		return
	}
	if server, err = find(c); err != nil {
		return
	}
	settings, err = c.ServerSettings(server.ID())
	return
}

func auditContext(c *apiwrite.Call, server *apiwrite.Resource, more ...any) *apiwrite.Map {
	return apiwrite.M(append([]any{"team_id", c.P.TeamID, "server_uuid", server.UUID(), "server_name", server.Get("name")}, more...)...)
}

// changed is array_intersect($allowed, array_keys($request->all())).
func changed(in apiwrite.Input, allowed []string) []string {
	out := []string{}
	for _, field := range allowed {
		if in.Has(field) {
			out = append(out, field)
		}
	}
	return out
}

func fill(settings *apiwrite.Record, in apiwrite.Input, allowed []string) error {
	for _, field := range allowed {
		if in.Has(field) {
			if err := settings.Set(field, in.Get(field)); err != nil {
				return err
			}
		}
	}
	return nil
}

// show gives the same fields as the GET route.
func show(c *apiwrite.Call, server *apiwrite.Resource, action string) (*apiwrite.Map, error) {
	var payload any
	var err error
	if action == "proxy" {
		payload, err = apidestinations.ProxySettings(c.Ctx, c.Tx, c.P, server.UUID())
	} else {
		payload, err = apiservers.Setting(c.Ctx, c.Tx, c.P, c.Effects, server.UUID(), action)
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	value, err := apiwrite.Decode(raw)
	fields, _ := value.(*apiwrite.Map)
	return fields, err
}

func reply(c *apiwrite.Call, server *apiwrite.Resource, action string) (*apiwrite.Response, error) {
	fields, err := show(c, server, action)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, fields)
}

var cleanupFields = []string{"docker_cleanup_frequency", "docker_cleanup_threshold", "force_docker_cleanup",
	"delete_unused_volumes", "delete_unused_networks", "disable_application_image_retention"}

func UpdateDockerCleanup(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, server, settings, err := open(c)
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("docker_cleanup_frequency", "string"),
		apiwrite.F("docker_cleanup_threshold", "integer|min:1|max:99"),
		apiwrite.F("force_docker_cleanup", "boolean"),
		apiwrite.F("delete_unused_volumes", "boolean"),
		apiwrite.F("delete_unused_networks", "boolean"),
		apiwrite.F("disable_application_image_retention", "boolean"),
	).Extra(in, cleanupFields...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if in.Has("docker_cleanup_frequency") {
		if _, err := schedule.Parse(in.Text("docker_cleanup_frequency")); err != nil {
			return nil, apiwrite.InvalidField("docker_cleanup_frequency", "Invalid Cron / Human expression for Docker Cleanup Frequency.")
		}
	}
	if in.Boolean("delete_unused_volumes", false) && !apiwrite.Bool(settings.Get("delete_unused_volumes")) && !c.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(403, "Missing required permissions: deploy. Deleting unused volumes removes data on the server, so it needs a token with the deploy permission.")
	}
	if err := fill(settings, in, cleanupFields); err != nil {
		return nil, err
	}
	if err := c.Save(settings); err != nil {
		return nil, err
	}
	if err := c.Audit("api.server.docker_cleanup.updated", auditContext(c, server, "changed_fields", changed(in, cleanupFields))); err != nil {
		return nil, err
	}
	return reply(c, server, "docker-cleanup")
}

func RunDockerCleanup(c *apiwrite.Call) (*apiwrite.Response, error) {
	server, err := find(c)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("delete_unused_volumes", "boolean"), apiwrite.F("delete_unused_networks", "boolean")).
		Extra(in, "delete_unused_volumes", "delete_unused_networks")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	settings, err := c.ServerSettings(server.ID())
	if err != nil {
		return nil, err
	}
	choose := func(field string) bool {
		if in.Has(field) {
			return in.Boolean(field, false)
		}
		return apiwrite.Bool(settings.Get(field))
	}
	volumes, networks := choose("delete_unused_volumes"), choose("delete_unused_networks")
	c.Dispatch(handoff.Job{Class: `App\Jobs\DockerCleanupJob`, Args: handoff.Args{
		"server": handoff.Model("Server", server.ID()), "manualCleanup": true, "deleteUnusedVolumes": volumes, "deleteUnusedNetworks": networks}})
	if err := c.Audit("api.server.docker_cleanup.run", auditContext(c, server, "delete_unused_volumes", volumes, "delete_unused_networks", networks)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Manual cleanup job started. Depending on the amount of data, this might take a while.")
}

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

var sentinelRules = []apiwrite.FieldRules{
	apiwrite.F("is_build_server_sentinel_enabled", "boolean"),
	apiwrite.F("is_metrics_enabled", "boolean"),
	apiwrite.F("is_sentinel_debug_enabled", "boolean"),
	apiwrite.F("sentinel_token", "string", "max:500", `regex:/\A[a-zA-Z0-9._\-+=\/]+\z/`),
	apiwrite.F("sentinel_metrics_refresh_rate_seconds", "integer|min:1"),
	apiwrite.F("sentinel_metrics_history_days", "integer|min:1"),
	apiwrite.F("sentinel_push_interval_seconds", "integer|min:10"),
	apiwrite.F("sentinel_custom_url", "nullable|url"),
	apiwrite.F("is_sentinel_pull_enabled", "boolean"),
	apiwrite.F("traffic_topn", "integer|min:1|max:1000"),
	apiwrite.F("traffic_sample_threshold", "integer|min:0"),
	apiwrite.F("traffic_retention_1h_days", "integer|min:1|max:365"),
	apiwrite.F("traffic_retention_1d_days", "integer|min:1|max:3650"),
	apiwrite.F("is_geoip_enabled", "boolean"),
	apiwrite.F("geoip_refresh_days", "integer|min:1"),
	apiwrite.F("geoip_maxmind_license_key", "nullable|string|max:255"),
	apiwrite.F("traffic_ip_mode", "string|in:full,anonymized,off"),
	apiwrite.F("is_container_log_archive_enabled", "boolean"),
	apiwrite.F("log_archive_max_file_mb", "integer|min:1|max:1024"),
	apiwrite.F("log_archive_max_total_mb", "integer|min:1|max:102400"),
	apiwrite.F("log_archive_retention_days", "integer|min:1|max:365"),
}

func UpdateSentinel(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, server, settings, err := open(c)
	if err != nil {
		return nil, err
	}
	fields := make([]string, len(sentinelRules))
	for i, rule := range sentinelRules {
		fields[i] = rule.Name
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), sentinelRules...).Extra(in, fields...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if in.Has("sentinel_token") && in.Text("sentinel_token") == "" {
		return nil, apiwrite.InvalidField("sentinel_token", "Invalid sentinel token characters.")
	}
	if err := fill(settings, in, fields); err != nil {
		return nil, err
	}
	if err := c.Save(settings); err != nil {
		return nil, err
	}
	if err := c.Audit("api.server.sentinel.updated", auditContext(c, server, "changed_fields", changed(in, fields))); err != nil {
		return nil, err
	}
	return reply(c, server, "sentinel")
}

func UpdateLogDrains(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, server, settings, err := open(c)
	if err != nil {
		return nil, err
	}
	var allowed []string
	var rules []apiwrite.FieldRules
	for _, flag := range logdrain.Flags {
		allowed = append(allowed, flag.Name)
		rules = append(rules, apiwrite.F(flag.Name, "boolean"))
	}
	for _, field := range logdrain.Fields {
		allowed = append(allowed, field.Name)
		rules = append(rules, apiwrite.F(field.Name, append([]any{"nullable"}, field.Rules...)...))
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), rules...).Extra(in, allowed...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}

	stored, _ := settings.Get("logdrain_config").(*apiwrite.Map)
	config := apiwrite.M()
	for _, kind := range stored.Keys() {
		if values, ok := stored.Get(kind).(*apiwrite.Map); ok {
			config.Set(kind, values)
		}
	}
	for _, field := range logdrain.Fields {
		kind := string(field.Type)
		switch {
		case in.Filled(field.Name):
			if config.Child(kind) == nil {
				config.Set(kind, apiwrite.M())
			}
			config.Child(kind).Set(field.Key, in.Get(field.Name))
		case in.Has(field.Name) && config.Child(kind) != nil:
			config.Child(kind).Delete(field.Key)
		}
	}
	for _, kind := range slices.Clone(config.Keys()) {
		if config.Child(kind).Len() == 0 {
			config.Delete(kind)
		}
	}

	kind := logdrain.Type(settings.Text("logdrain_type"))
	var enabled []logdrain.Flag
	for _, flag := range logdrain.Flags {
		if in.Has(flag.Name) && in.Boolean(flag.Name, false) {
			enabled = append(enabled, flag)
		} else if in.Has(flag.Name) && kind == flag.Type {
			kind = ""
		}
	}
	errs := apiwrite.NewErrors()
	if len(enabled) > 1 {
		for _, flag := range enabled {
			errs.Add(flag.Name, "Only one log drain can be enabled at a time.")
		}
		return nil, apiwrite.Invalid(errs)
	}
	if len(enabled) == 1 {
		if kind != "" && kind != enabled[0].Type {
			return nil, apiwrite.InvalidField(enabled[0].Name, enabled[0].Type.Label()+" cannot be enabled together with another log drain.")
		}
		kind = enabled[0].Type
	}
	if kind != "" {
		values := apiwrite.M()
		var used []apiwrite.FieldRules
		for i, field := range logdrain.Fields {
			if field.Type != kind {
				continue
			}
			value := config.Child(string(kind)).Get(field.Key)
			if field.Required && apiwrite.Blank(value) {
				errs.Add(field.Name, field.Label+" is required when the "+kind.Label()+" log drain is enabled.")
			}
			values.Set(field.Name, value)
			used = append(used, rules[len(logdrain.Flags)+i])
		}
		// The request can turn a drain on without its other fields, so check the stored values too.
		if !errs.Any() {
			errs = apiwrite.Input{Map: values}.Validate(apiwrite.APIMessages(nil), used...)
		}
		if errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
	}
	var newType, newConfig any
	if kind != "" {
		newType = string(kind)
	}
	if config.Len() > 0 {
		newConfig = config
	}
	if err := settings.Fill(apiwrite.M("logdrain_type", newType, "logdrain_config", newConfig)); err != nil {
		return nil, err
	}
	if err := c.Save(settings); err != nil {
		return nil, err
	}
	if _, ok, err := functional(c, server); err != nil {
		return nil, err
	} else if ok {
		action := `App\Actions\Server\StopLogDrain`
		if kind != "" {
			action = `App\Actions\Server\StartLogDrain`
		}
		c.Dispatch(handoff.Job{Class: action, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
	}
	if err := c.Audit("api.server.log_drains.updated", auditContext(c, server, "changed_fields", changed(in, allowed))); err != nil {
		return nil, err
	}
	return reply(c, server, "log-drains")
}

// functional is $server->isFunctional().
func functional(c *apiwrite.Call, server *apiwrite.Resource) (*serverstate.Server, bool, error) {
	state, err := serverstate.Load(c.Ctx, c.Tx, server.ID())
	if err != nil {
		return nil, false, err
	}
	return state, (&serverstate.Env{}).Functional(state), nil
}

var scanLimits = []struct{ field, event string }{
	{"image_scan_memory_mb", "api.server.image_scanner_memory_changed"},
	{"image_scan_syft_timeout", "api.server.image_scanner_syft_timeout_changed"},
	{"image_scan_grype_timeout", "api.server.image_scanner_grype_timeout_changed"},
	{"image_scan_cpus", "api.server.image_scanner_cpus_changed"},
	{"image_rescan_days", "api.server.image_rescan_days_changed"},
}

// fitting is ScannerCommands::optionsUpTo(): the options that the server has the capacity for, or the smallest one.
func fitting(options []float64, capacity int64) []string {
	var out []string
	for _, option := range options {
		if capacity <= 0 || option <= float64(capacity) {
			out = append(out, strconv.FormatFloat(option, 'f', -1, 64))
		}
	}
	if out == nil {
		out = []string{strconv.FormatFloat(options[0], 'f', -1, 64)}
	}
	return out
}

func UpdateImageScanning(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, server, settings, err := open(c)
	if err != nil {
		return nil, err
	}
	metadata, _ := server.Get("server_metadata").(*apiwrite.Map)
	memory := fitting([]float64{1024, 2048, 4096, 8192}, apiwrite.Int(metadata.Get("memory_bytes"))/(1024*1024))
	cpus := fitting([]float64{0.5, 1, 2, 4}, apiwrite.Int(metadata.Get("cpus")))
	fields, limits := []string{"is_image_scan_enabled"}, []string{}
	for _, limit := range scanLimits {
		limits = append(limits, limit.field)
	}
	fields = append(fields, limits...)
	const timeouts = "in:300,600,1200,1800,3600"
	errs := in.Validate(apiwrite.APIMessages(apiwrite.Messages{
		"image_scan_memory_mb.in": "This server allows: " + strings.Join(memory, ", ") + ". A higher limit is more than the memory of the server.",
		"image_scan_cpus.in":      "This server allows: " + strings.Join(cpus, ", ") + ". A higher limit is more than the CPU count of the server.",
	}),
		apiwrite.F("is_image_scan_enabled", "required_without_all:"+strings.Join(limits, ","), "boolean"),
		apiwrite.F("image_scan_memory_mb", "integer", "in:"+strings.Join(memory, ",")),
		apiwrite.F("image_scan_syft_timeout", "integer", timeouts),
		apiwrite.F("image_scan_grype_timeout", "integer", timeouts),
		apiwrite.F("image_scan_cpus", "numeric", "in:"+strings.Join(cpus, ",")),
		apiwrite.F("image_rescan_days", "integer", "in:1,3,7,14,30,0"),
	).Extra(in, fields...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	managedElsewhere := apiwrite.FailMessage(409, "This server is managed by another Coolify instance.")
	transferred := apiwrite.TransferredAway(server.Record)
	if len(changed(in, limits)) > 0 {
		if transferred {
			return nil, managedElsewhere
		}
		if err := fill(settings, in, limits); err != nil {
			return nil, err
		}
		if err := c.Save(settings); err != nil {
			return nil, err
		}
		for _, limit := range scanLimits {
			if in.Has(limit.field) {
				if err := c.Audit(limit.event, auditContext(c, server)); err != nil {
					return nil, err
				}
			}
		}
	}
	if in.Has("is_image_scan_enabled") {
		enabled := in.Boolean("is_image_scan_enabled", false)
		if enabled && transferred {
			return nil, managedElsewhere
		}
		if err := settings.Set("is_image_scan_enabled", enabled); err != nil {
			return nil, err
		}
		if err := c.Save(settings); err != nil {
			return nil, err
		}
		event := "api.server.image_scanning_disabled"
		if enabled {
			event = "api.server.image_scanning_enabled"
			c.Dispatch(handoff.Job{Class: `App\Jobs\PrepareImageScannerJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
		}
		if err := c.Audit(event, auditContext(c, server)); err != nil {
			return nil, err
		}
		if err := markScanner(c, server.ID(), enabled); err != nil {
			return nil, err
		}
	}
	return reply(c, server, "image-scanning")
}

// markScanner writes the state that the settings page shows. The reply reads it, so it does not wait for the commit.
func markScanner(c *apiwrite.Call, server int64, enabled bool) error {
	cache := remote.RedisCache{Values: c.Effects.Redis, Prefix: c.Effects.Prefix}
	key := "image-scan-prepare:" + strconv.FormatInt(server, 10)
	if enabled {
		return cache.Put(c.Ctx, key, "pulling", time.Hour)
	}
	for _, suffix := range []string{"", ":failed-step", ":built-at", ":disk-used"} {
		if err := cache.Forget(c.Ctx, key+suffix); err != nil {
			return err
		}
	}
	return nil
}
