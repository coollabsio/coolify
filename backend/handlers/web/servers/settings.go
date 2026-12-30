package servers

import (
	"database/sql"
	"errors"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/logdrain"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/sshkeys"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

func title(s *Server, page string) string {
	return phpvalue.Limit(s.Name, 10) + " > " + page + " | Coolify"
}

// findOrList finds a server of the current team. Without one, response opens the server list, as the Livewire pages do.
func findOrList(c *webauth.Context) (s *Server, response *webauth.Response, err error) {
	s, err = Find(c, c.Params["server_uuid"])
	var abort *webauth.Abort
	if errors.As(err, &abort) {
		return nil, c.Redirect(c.Path("server.index")), nil
	}
	return s, nil, err
}

// withErrors adds the errors prop of a refused form.
func withErrors(props inertia.Props, errors inertia.Props) inertia.Props {
	if len(errors) > 0 {
		props = props.With("errors", errors)
	}
	return props
}

// Swarm is ServerSwarmController::show().
func Swarm(c *webauth.Context) (*webauth.Response, error) { return swarmPage(c, nil) }

const swarmDeprecation = "Docker Swarm is deprecated and will be removed in Coolify v5. Coolify v5 will be replacing Swarm with native Docker Compose replicas and our own scaling solution. Existing Swarm deployments will continue to work on v4 as-is. We do not recommend setting up new Swarm deployments for the time being."

func swarmPage(c *webauth.Context, form inertia.Props) (*webauth.Response, error) {
	s, response, err := findOrList(c)
	if s == nil {
		return response, err
	}
	uses, err := teamUsesSwarm(c, s.TeamID)
	if err != nil {
		return nil, err
	}
	saved := inertia.P("isSwarmManager", s.SwarmManager, "isSwarmWorker", s.SwarmWorker)
	if form == nil {
		form = saved
	}
	return Render(c, s, "server.swarm", "Server/Swarm", inertia.P("title", title(s, "Swarm"), "canUseSwarm", uses, "canUpdate", s.Admin(c),
		"deprecation", swarmDeprecation, "saved", saved, "form", form, "url", c.Path("server.swarm.update", "server_uuid", s.UUID)))
}

// advancedFields are the fields of UpdateServerAdvancedSettings and their columns.
var advancedFields = []struct{ name, column string }{
	{"serverDiskUsageCheckFrequency", "server_disk_usage_check_frequency"},
	{"serverDiskUsageNotificationThreshold", "server_disk_usage_notification_threshold"},
	{"serverDiskUsageNotificationIntervalHours", "server_disk_usage_notification_interval_hours"},
	{"concurrentBuilds", "concurrent_builds"},
	{"dynamicTimeout", "dynamic_timeout"},
	{"deploymentQueueLimit", "deployment_queue_limit"},
	{"backupCompressionCpuPercentage", "backup_compression_cpu_percentage"},
}

// Advanced is ServerAdvancedController::show().
func Advanced(c *webauth.Context) (*webauth.Response, error) { return advancedPage(c, nil, nil) }

func advancedPage(c *webauth.Context, form, errors inertia.Props) (*webauth.Response, error) {
	s, response, err := findOrList(c)
	if s == nil {
		return response, err
	}
	if form == nil {
		for _, field := range advancedFields {
			form = form.With(field.name, s.Settings.Get(field.column))
		}
	}
	props := inertia.P("title", title(s, "Advanced"), "canUpdate", s.Admin(c), "form", form, "url", c.Path("server.advanced.update", "server_uuid", s.UUID))
	if slots := jobSlots(c); slots > 0 {
		props = props.With("jobSlots", slots)
		if c.User.InstanceAdmin() {
			props = props.With("workersUrl", c.Path("settings.workers"))
		}
	}
	return Render(c, s, "server.advanced", "Server/Advanced", withErrors(props, errors))
}

// jobSlots is the highest number of concurrent builds that has an effect, or 0 when the page shows no limit. Coolify Cloud
// has a pool for the deployments of all teams, which is not a limit of one server.
func jobSlots(c *webauth.Context) int {
	queue, ok := c.Acting().Queue.(*handoff.Queue)
	if c.Cloud() || !ok {
		return 0
	}
	slots, err := live.JobSlots(c, queue)
	if err != nil {
		log.Printf("server page: cannot read the slots of the workers: %v", err)
		return 0
	}
	return slots
}

// PrivateKey is ServerPrivateKeyController::show().
func PrivateKey(c *webauth.Context) (*webauth.Response, error) { return privateKeyPage(c, nil) }

func privateKeyPage(c *webauth.Context, errors inertia.Props) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	keys := []inertia.Props{}
	err = webshell.Rows(c, `SELECT id,name,description,private_key FROM private_keys WHERE team_id=$1 AND NOT is_git_related ORDER BY id IS DISTINCT FROM $2,id`, func(rows *sql.Rows) error {
		var id int64
		var name string
		var description *string
		var sealed string
		if err := rows.Scan(&id, &name, &description, &sealed); err != nil {
			return err
		}
		public := "Error loading private key"
		if private, err := cryptreader.String(c.App.Crypt, sealed); err == nil {
			public = sshkeys.PublicKey(private)
		}
		keys = append(keys, inertia.P("id", id, "name", name, "description", description, "publicKey", public, "isActive", s.PrivateKeyID.Valid && s.PrivateKeyID.Int64 == id))
		return nil
	}, s.TeamID, s.PrivateKeyID)
	if err != nil {
		return nil, err
	}
	create, err := places.WritesTeam(c)
	if err != nil {
		return nil, err
	}
	link := func(route string) string { return c.Path("server.private-key."+route, "server_uuid", s.UUID) }
	var form any
	if create {
		form = inertia.P("teamId", c.Team.ID, "url", link("store"), "inspectUrl", link("inspect"), "generateUrl", link("generate"))
	}
	return Render(c, s, "server.private-key", "Server/PrivateKey", withErrors(inertia.P("title", title(s, "Private Key"), "canUpdate", s.Admin(c),
		"isTransferredAway", s.IsTransferredAway(), "privateKeys", keys, "create", form, "urls", inertia.P("use", link("use"), "check", link("check"))), errors))
}

// provider is AssignServerCloudProviderToken::providerOf(). hosted tells whether a provider created the server.
func (s *Server) provider() (key, name string, hosted bool) {
	key, name = "hetzner", "Hetzner"
	switch {
	case apiwrite.Filled(s.Row.Get("vultr_instance_id")):
		key, name = "vultr", "Vultr"
	case apiwrite.Filled(s.Row.Get("digitalocean_droplet_id")):
		key, name = "digitalocean", "DigitalOcean"
	case apiwrite.Filled(s.Row.Get("hostinger_virtual_machine_id")):
		key, name = "hostinger", "Hostinger"
	}
	for _, column := range providerColumns {
		hosted = hosted || apiwrite.Bool(s.Row.Get(column))
	}
	return key, name, hosted
}

var providerColumns = []string{"hetzner_server_id", "vultr_instance_id", "digitalocean_droplet_id", "hostinger_virtual_machine_id"}

// CloudToken is ServerCloudProviderTokenController::show().
func CloudToken(c *webauth.Context) (*webauth.Response, error) { return cloudTokenPage(c, nil) }

func cloudTokenPage(c *webauth.Context, errors inertia.Props) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	provider, name, hosted := s.provider()
	tokens := []inertia.Props{}
	if hosted {
		list, err := models.ListOwned[models.CloudProviderToken](c, s.TeamID, "", "provider=$2", provider)
		if err != nil {
			return nil, err
		}
		for _, token := range list {
			description := phpvalue.OrEmpty(token.Description)
			if description == "" || description == "0" {
				var created time.Time
				if token.CreatedAt != nil {
					created = *token.CreatedAt
				}
				description = "Created " + phptime.Ago(created, c.App.Now())
			}
			tokens = append(tokens, inertia.P("id", token.ID, "name", token.Name, "description", description, "active", s.Row.Get("cloud_provider_token_id") == token.ID))
		}
	}
	var create any
	if c.Team.Admin() {
		create = inertia.P("teamId", c.Team.ID)
	}
	link := func(route string) string { return c.Path("server.cloud-provider-token."+route, "server_uuid", s.UUID) }
	return Render(c, s, "server.cloud-provider-token", "Server/CloudProviderToken", withErrors(inertia.P("title", title(s, "Cloud Token"), "hasProvider", hosted,
		"provider", provider, "providerName", name, "tokens", tokens, "canUpdate", s.Admin(c), "create", create,
		"urls", inertia.P("validate", link("validate"), "use", link("use"), "store", link("store"))), errors))
}

// logDrainFields are the fields of the log drain drivers in the order of the page. A secret is only for users who can
// update the server.
var logDrainFields = []struct {
	kind   logdrain.Type
	fields []logDrainField
}{
	{logdrain.NewRelic, []logDrainField{{"license_key", true, ""}, {"base_uri", false, ""}}},
	{logdrain.Axiom, []logDrainField{{"api_key", true, ""}, {"dataset_name", false, ""}, {"domain", false, "us-east-1.aws.edge.axiom.co"}}},
	{logdrain.Cloudwatch, []logDrainField{{"region", false, ""}, {"group", false, ""}, {"stream_prefix", false, ""}}},
	{logdrain.Custom, []logDrainField{{"config", true, ""}, {"parser_config", true, ""}}},
}

type logDrainField struct {
	key      string
	secret   bool
	standard string
}

// LogDrains is ServerLogDrainsController::show().
func LogDrains(c *webauth.Context) (*webauth.Response, error) { return logDrainsPage(c, nil, nil, "") }

// logDrainsPage shows the saved drains, or form after a refused request. selected is the destination that the form showed.
func logDrainsPage(c *webauth.Context, form, errors inertia.Props, selected string) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	update := s.Admin(c)
	active := s.LogDrain.String
	options := []inertia.Props{}
	for _, drain := range logDrainFields {
		options = append(options, inertia.P("value", string(drain.kind), "label", drain.kind.Label()))
	}
	if form == nil {
		config, err := s.logDrainConfig(c, update)
		if err != nil {
			return nil, err
		}
		if active != "" {
			selected = active
		} else if selected == "" {
			selected = string(logdrain.NewRelic)
		}
		form = inertia.P("selectedLogDrainType", selected, "logDrainConfig", config)
	}
	link := func(route string) string { return c.Path("server.log-drains."+route, "server_uuid", s.UUID) }
	return Render(c, s, "server.log-drains", "Server/LogDrains", withErrors(inertia.P("title", title(s, "Log Drains"), "isFunctional", s.Functional(),
		"canUpdate", update, "drainActive", s.LogDrain.Valid, "logDrainTypes", options, "logDrainType", phpvalue.OrNil(active), "form", form,
		"urls", inertia.P("submit", link("submit"), "toggle", link("instant"))), errors))
}

func (s *Server) logDrainConfig(c *webauth.Context, update bool) (inertia.Props, error) {
	saved := apiwrite.M()
	if sealed := s.Setting("logdrain_config"); sealed != "" {
		text, err := cryptreader.String(c.App.Crypt, sealed)
		if err != nil {
			return nil, err
		}
		if m, _ := decoded(text).(*apiwrite.Map); m != nil {
			saved = m
		}
	}
	out := inertia.P()
	for _, drain := range logDrainFields {
		values, _ := saved.Get(string(drain.kind)).(*apiwrite.Map)
		config := inertia.P()
		for _, field := range drain.fields {
			var value any
			if values != nil && (update || !field.secret) {
				value = values.Get(field.key)
			}
			if apiwrite.Filled(value) {
				value = apiwrite.String(value)
			} else {
				value = phpvalue.OrNil(field.standard)
			}
			config = append(config, inertia.Prop{Name: field.key, Value: value})
		}
		out = append(out, inertia.Prop{Name: string(drain.kind), Value: config})
	}
	return out, nil
}

// sentinelUnavailable is sentinelUnavailableReason().
func (s *Server) sentinelUnavailable() string {
	switch {
	case s.IsBuild() && !s.BuildSentinel:
		return "Sentinel is off on this build server."
	case s.IsSwarm():
		return "Sentinel does not run on Swarm servers."
	case s.Server.Settings.ForceDisabled:
		return "Sentinel does not run on a disabled server."
	case s.IsTransferredAway():
		return "Sentinel does not run on a server that was transferred to another Coolify instance."
	}
	return ""
}

// metricsFields are the fields of UpdateServerMetricsSettings and their columns.
var metricsFields = []struct{ name, column string }{
	{"sentinelMetricsRefreshRateSeconds", "sentinel_metrics_refresh_rate_seconds"},
	{"sentinelMetricsHistoryDays", "sentinel_metrics_history_days"},
	{"sentinelPushIntervalSeconds", "sentinel_push_interval_seconds"},
}

// Metrics is ServerMetricsController::show().
func Metrics(c *webauth.Context) (*webauth.Response, error) { return metricsPage(c, nil) }

// findOrPlain404 is the lookup of the Livewire pages whose handleError() gives a 404 without the name of the model.
func findOrPlain404(c *webauth.Context, uuid string) (*Server, error) {
	s, err := Find(c, uuid)
	var abort *webauth.Abort
	if errors.As(err, &abort) {
		return nil, webauth.NotFound
	}
	return s, err
}

func metricsPage(c *webauth.Context, form inertia.Props) (*webauth.Response, error) {
	s, err := findOrPlain404(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if form == nil {
		for _, field := range metricsFields {
			form = form.With(field.name, s.Settings.Get(field.column))
		}
	}
	link := func(route string) string { return c.Path(route, "server_uuid", s.UUID) }
	return Render(c, s, "server.metrics", "Server/Metrics", inertia.P("title", title(s, "Metrics"), "metricsEnabled", s.Is("is_metrics_enabled"),
		"sentinelUnavailableReason", phpvalue.OrNil(s.sentinelUnavailable()), "canUpdate", s.Admin(c), "form", form,
		"urls", inertia.P("save", link("server.metrics.save"), "toggle", link("server.metrics.toggle"), "data", c.Path("server.metrics.data", "uuid", s.UUID),
			"sentinel", link("server.sentinel"))))
}
