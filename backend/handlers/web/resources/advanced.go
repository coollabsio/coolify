package resources

import (
	"cmp"
	"encoding/base64"
	"log"
	"reflect"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/deployqueue"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/servers"
	"app/internal/serversetup"
	"app/internal/serverstate"
	"app/internal/webauth"
	"app/models"
)

// Advanced is the section "Advanced".
var Advanced = Section{Component: "Advanced", Props: advancedProps}

// Fields of SaveApplicationAdvancedSettings::SETTINGS_COLUMNS. The ones in advancedTexts are not booleans.
var advancedColumns = [][2]string{
	{"isForceHttpsEnabled", "is_force_https_enabled"}, {"isGitSubmodulesEnabled", "is_git_submodules_enabled"}, {"isGitLfsEnabled", "is_git_lfs_enabled"},
	{"isGitShallowCloneEnabled", "is_git_shallow_clone_enabled"}, {"isAutoDeployEnabled", "is_auto_deploy_enabled"},
	{"isAutoCancelQueuedDeploymentsEnabled", "is_auto_cancel_queued_deployments_enabled"},
	{"isAutoCancelBuildingDeploymentsEnabled", "is_auto_cancel_building_deployments_enabled"}, {"isLogDrainEnabled", "is_log_drain_enabled"},
	{"isGpuEnabled", "is_gpu_enabled"}, {"gpuDriver", "gpu_driver"}, {"gpuCount", "gpu_count"}, {"gpuDeviceIds", "gpu_device_ids"}, {"gpuOptions", "gpu_options"},
	{"isBuildServerEnabled", "is_build_server_enabled"}, {"isConsistentContainerNameEnabled", "is_consistent_container_name_enabled"},
	{"customInternalName", "custom_internal_name"}, {"customContainerNamePrefix", "custom_container_name_prefix"}, {"isGzipEnabled", "is_gzip_enabled"},
	{"isStripprefixEnabled", "is_stripprefix_enabled"}, {"isRawComposeDeploymentEnabled", "is_raw_compose_deployment_enabled"},
	{"isConnectToDockerNetworkEnabled", "connect_to_docker_network"}, {"disableBuildCache", "disable_build_cache"},
	{"injectBuildArgsToDockerfile", "inject_build_args_to_dockerfile"}, {"includeSourceCommitInBuild", "include_source_commit_in_build"},
	{"includeNetworkHostsInBuild", "include_network_hosts_in_build"},
}

var advancedTexts = map[string][]any{
	"gpuDriver": {"string"}, "gpuCount": {"string|nullable"}, "gpuDeviceIds": {"string|nullable"}, "gpuOptions": {"string|nullable"},
	"customInternalName":        {"nullable|string|max:255", `regex:/\A[a-zA-Z0-9][a-zA-Z0-9._-]*\z/`},
	"customContainerNamePrefix": {"string|nullable|max:30"},
}

func advancedRules() []apiwrite.FieldRules {
	var rules []apiwrite.FieldRules
	for _, field := range advancedColumns {
		rule := advancedTexts[field[0]]
		if rule == nil {
			rule = []any{"required|boolean"}
		}
		rules = append(rules, apiwrite.F(field[0], rule...))
	}
	return append(rules, apiwrite.F("stopGracePeriod", "string|nullable"), apiwrite.F("maxRestartCount", "required|integer|min:0"))
}

func (p *Page) maintenanceHosts() ([]*Host, error) {
	host, err := p.Host()
	if err != nil {
		return nil, err
	}
	var hosts []*Host
	if host != nil {
		hosts = append(hosts, host)
	}
	if p.Type != "application" {
		return hosts, nil
	}
	extra, err := p.extraHosts()
	for _, other := range extra {
		if !slices.ContainsFunc(hosts, func(h *Host) bool { return h.ID == other.ID }) {
			hosts = append(hosts, other.Host)
		}
	}
	return hosts, err
}

// updatesServer is ServerPolicy::update().
func (p *Page) updatesServer(id int64) (bool, error) {
	team, err := models.Value[models.Server, int64](models.WithTrashed(p.Unit.Ctx), "team_id", "id=$1", id)
	if err != nil {
		return false, err
	}
	member := p.User.TeamByID(team)
	return member != nil && member.Admin(), nil
}

func advancedProps(p *Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	settings, err := p.Settings()
	if err != nil {
		return nil, err
	}
	host, err := p.Host()
	if err != nil {
		return nil, err
	}
	resolver := any("none")
	if host != nil {
		stored, err := models.Value[models.ServerSetting, *string](p.Unit.Ctx, "traefik_certificate_resolver", "server_id=$1", host.ID)
		if err != nil {
			return nil, err
		}
		if stored != nil && !apiwrite.Blank(*stored) {
			resolver = *stored
		}
	}
	hosts, err := p.maintenanceHosts()
	if err != nil {
		return nil, err
	}
	updatesServer, servers := false, []inertia.Props{}
	for i, h := range hosts {
		if i == 0 {
			if updatesServer, err = p.updatesServer(h.ID); err != nil {
				return nil, err
			}
		}
		server, err := p.gpuServer(h)
		if err != nil {
			return nil, err
		}
		servers = append(servers, server)
	}
	return inertia.P(
		"canUpdate", update,
		"uuid", p.Record.UUID(),
		"isGitBased", p.gitBased(),
		"isArchiveSource", apiwrite.Bool(p.Record.Raw("is_archive_source")),
		"isCompose", p.Record.Text("build_pack") == "dockercompose",
		"labelsManagedByCoolify", settings.IsContainerLabelReadonlyEnabled,
		"isTraefikProxy", host != nil && host.Proxy == "TRAEFIK",
		"serverCertificateResolver", resolver,
		"maxContainerNamePrefixLength", 30,
		"stopGracePeriod", inertia.P("default", 30, "min", 1, "max", 3600),
		"rollingUpdateDrain", inertia.P("default", 5, "max", 300),
		"gpu", inertia.P("canRefresh", slices.ContainsFunc(hosts, func(h *Host) bool { return h.Functional }), "canUpdateServer", updatesServer, "servers", servers),
		"form", advancedForm(apiwrite.Int(p.Record.Raw("max_restart_count")), settings),
		"generalUrl", p.Link("configuration")+"#container-labels-section",
		"url", p.Link("advanced.save")), nil
}

func (p *Page) gpuServer(h *Host) (inertia.Props, error) {
	server, err := models.FirstOrFail[models.Server](models.WithTrashed(p.Unit.Ctx), "", "id=$1", h.ID)
	if err != nil {
		return nil, err
	}
	stored, _ := server.ServerMetadata.Decode().(*apiwrite.Map)
	if stored == nil {
		stored = apiwrite.M()
	}
	checked := any(nil)
	if at, ok := phptime.Parse(apiwrite.String(stored.Get("collected_at"))); ok {
		checked = phptime.Ago(at, p.Unit.Now())
	}
	found := any(nil)
	if list, ok := stored.Get("gpus").([]any); ok {
		gpus := []inertia.Props{}
		for _, item := range list {
			gpu, _ := item.(*apiwrite.Map)
			if gpu == nil {
				gpu = apiwrite.M()
			}
			text := func(key string) any {
				if value := gpu.Get(key); value != nil {
					return value
				}
				return ""
			}
			gpus = append(gpus, inertia.P("index", gpu.Get("index"), "name", text("name"),
				"memoryGb", phpvalue.Round(apiwrite.Float(gpu.Get("memory_mb"))/1024, 1), "uuid", text("uuid")))
		}
		found = gpus
	}
	return inertia.P("id", h.ID, "name", h.Name, "url", p.Path("server.show", "server_uuid", server.UUID), "checked", checked, "gpus", found,
		"toolkit", apiwrite.Bool(stored.Get("nvidia_container_toolkit"))), nil
}

// advancedForm is SaveApplicationAdvancedSettings::fields().
func advancedForm(maxRestarts int64, settings *models.ApplicationSetting) inertia.Props {
	resolver, mode, name := phpvalue.OrEmpty(settings.TraefikCertificateResolver), "custom", any(nil)
	switch {
	case apiwrite.Blank(resolver):
		mode = "server"
	case resolver == "none":
		mode = "none"
	default:
		name = resolver
	}
	grace := phpvalue.Nullable(settings.StopGracePeriod)
	if grace == nil {
		grace = ""
	}
	return inertia.P(
		"isForceHttpsEnabled", settings.IsForceHTTPSEnabled,
		"isGzipEnabled", settings.IsGzipEnabled,
		"isStripprefixEnabled", settings.IsStripprefixEnabled,
		"certificateResolverMode", mode,
		"certificateResolverName", name,
		"isLogDrainEnabled", settings.IsLogDrainEnabled,
		"isGitSubmodulesEnabled", settings.IsGitSubmodulesEnabled,
		"isGitLfsEnabled", settings.IsGitLfsEnabled,
		"isGitShallowCloneEnabled", settings.IsGitShallowCloneEnabled,
		"isAutoDeployEnabled", settings.IsAutoDeployEnabled,
		"isAutoCancelQueuedDeploymentsEnabled", settings.IsAutoCancelQueuedDeploymentsEnabled,
		"isAutoCancelBuildingDeploymentsEnabled", settings.IsAutoCancelBuildingDeploymentsEnabled,
		"isGpuEnabled", settings.IsGPUEnabled,
		"gpuDriver", settings.GPUDriver,
		"gpuCount", settings.GPUCount,
		"gpuDeviceIds", settings.GPUDeviceIDs,
		"gpuOptions", settings.GPUOptions,
		"isBuildServerEnabled", settings.IsBuildServerEnabled,
		"isConsistentContainerNameEnabled", settings.IsConsistentContainerNameEnabled,
		"customInternalName", settings.CustomInternalName,
		"customContainerNamePrefix", settings.CustomContainerNamePrefix,
		"isRawComposeDeploymentEnabled", settings.IsRawComposeDeploymentEnabled,
		"isConnectToDockerNetworkEnabled", settings.ConnectToDockerNetwork,
		"disableBuildCache", settings.DisableBuildCache,
		"injectBuildArgsToDockerfile", settings.InjectBuildArgsToDockerfile,
		"includeSourceCommitInBuild", settings.IncludeSourceCommitInBuild,
		"includeNetworkHostsInBuild", settings.IncludeNetworkHostsInBuild,
		"maxRestartCount", maxRestarts,
		"stopGracePeriod", grace,
		"rollingUpdateDrainSeconds", min(max(settings.RollingUpdateDrainSeconds, 0), 300))
}

var advancedActions = map[string]func(*Page) (string, error){
	"instantSave":                   saveSwitches,
	"submit":                        saveGPU,
	"saveCustomName":                saveCustomName,
	"saveCustomNamePrefix":          saveNamePrefix,
	"saveCertificateResolver":       saveResolver,
	"saveStopGracePeriod":           saveGracePeriod,
	"saveRollingUpdateDrainSeconds": saveDrain,
	"saveMaxRestartCount":           saveRestartLimit,
	"refreshGpus":                   refreshGPUs,
}

func SaveAdvanced(p *Page) (*webauth.Response, error) {
	in := p.Form()
	if err := invalid(in.Validate(nil, apiwrite.F("action", "required|string|in:instantSave,submit,saveCustomName,saveCustomNamePrefix,saveCertificateResolver,saveStopGracePeriod,saveRollingUpdateDrainSeconds,saveMaxRestartCount,refreshGpus"))); err != nil {
		return nil, err
	}
	action := in.Text("action")
	if action != "refreshGpus" {
		if err := p.Authorize("update"); err != nil {
			return nil, err
		}
	}
	text, err := advancedActions[action](p)
	if text, ok := thrown(err); ok {
		return Error(p.Context, phpvalue.EscapeHTML(text))
	}
	if err != nil {
		return nil, err
	}
	return Success(p.Context, text)
}

// advancedValues are the fields of the request with the types of the form. override replaces one field.
func (p *Page) advancedValues(validate bool, override ...any) (*apiwrite.Map, error) {
	in, values := p.Form(), apiwrite.M()
	for _, rule := range advancedRules() {
		value := in.Get(rule.Name)
		if number, ok := value.(int64); ok && (rule.Name == "gpuCount" || rule.Name == "stopGracePeriod") {
			value = apiwrite.String(number)
		}
		values.Set(rule.Name, value)
	}
	if values.Get("gpuDriver") == nil {
		values.Set("gpuDriver", "")
	}
	for i := 0; i < len(override); i += 2 {
		values.Set(override[i].(string), override[i+1])
	}
	if validate {
		if errs := (apiwrite.Input{Map: values}).Validate(nil, advancedRules()...); errs.Any() {
			return nil, webauth.Refusal(errs.Summary())
		}
	}
	for _, field := range advancedColumns {
		if advancedTexts[field[0]] == nil && values.Get(field[0]) != nil {
			values.Set(field[0], (apiwrite.Input{Map: values}).Boolean(field[0], false))
		}
	}
	return values, nil
}

func (p *Page) nameInUse(name string) (bool, error) {
	host, err := p.Host()
	if err != nil {
		return false, err
	}
	if host == nil {
		return false, errNoServer
	}
	return application.NameInUse(p.Unit, name, host.ID, p.Record.ID())
}

const (
	prefixInUse = "This container name prefix is already in use by another application on this Coolify instance."
	nameInUse   = "This custom container name is already in use by another application on this server."
)

// saveAdvancedValues is SaveApplicationAdvancedSettings::handle().
func (p *Page) saveAdvancedValues(values *apiwrite.Map) error {
	settings, err := p.freshSettings()
	if err != nil {
		return err
	}
	if prefix := apiwrite.String(values.Get("customContainerNamePrefix")); !apiwrite.Blank(prefix) && phpvalue.OrEmpty(settings.CustomContainerNamePrefix) != prefix {
		if !apiwrite.Regex(`/\A[a-z0-9]+(?:-[a-z0-9]+)*\z/`).Match(prefix) {
			return webauth.Refusal("The container name prefix may only contain lowercase letters, numbers, and single hyphens between them.")
		}
		if used, err := p.nameInUse(prefix); err != nil || used {
			return cmp.Or[error](err, webauth.Refusal(prefixInUse))
		}
	}
	if name := apiwrite.String(values.Get("customInternalName")); !apiwrite.Blank(name) && phpvalue.OrEmpty(settings.CustomInternalName) != name {
		if used, err := p.nameInUse(name); err != nil || used {
			return cmp.Or[error](err, webauth.Refusal(nameInUse))
		}
	}
	if values.Get("isAutoCancelBuildingDeploymentsEnabled") == true {
		values.Set("isAutoCancelQueuedDeploymentsEnabled", true)
	}
	if values.Get("isBuildServerEnabled") == true && !settings.IsBuildServerEnabled && !p.Access.Allows("write", "", "", "") {
		return webauth.Translated(apiwrite.Denied(deployqueue.UseBuildServersMessage))
	}
	rec, err := models.Record(p.Unit.Ctx, settings)
	if err != nil {
		return err
	}
	for _, field := range advancedColumns {
		if err := rec.Set(field[1], values.Get(field[0])); err != nil {
			return err
		}
	}
	return p.saveSettings(rec, rec.Dirty())
}

const (
	// errNoServer is what PHP says when the destination does not exist anymore.
	errNoServer = webauth.Refusal(`Attempt to read property "server" on null`)
	arrayAsText = webauth.Refusal("Array to string conversion")
)

// resetLabels is SaveApplicationAdvancedSettings::resetDefaultLabels().
func (p *Page) resetLabels() error {
	settings, err := p.Settings()
	if err != nil || !settings.IsContainerLabelReadonlyEnabled {
		return err
	}
	return p.generateLabels()
}

// generateLabels is GenerateApplicationLabels.
func (p *Page) generateLabels() error {
	app, err := p.app()
	if err != nil {
		return err
	}
	labels, err := app.Labels()
	if err != nil {
		return err
	}
	if err := p.Record.Set("custom_labels", base64.StdEncoding.EncodeToString([]byte(labels))); err != nil {
		return err
	}
	return p.save(p.Record)
}

func saveSwitches(p *Page) (string, error) {
	values, err := p.advancedValues(true)
	if err != nil {
		return "", err
	}
	if values.Get("isLogDrainEnabled") == true {
		host, err := p.Host()
		if err != nil {
			return "", err
		}
		if host == nil {
			return "", errNoServer
		}
		enabled, err := models.Exists[models.ServerSetting](p.Unit.Ctx, "server_id=$1 AND logdrain_type IS NOT NULL", host.ID)
		if err != nil {
			return "", err
		}
		if !enabled {
			values.Set("isLogDrainEnabled", false)
			if err := p.saveAdvancedValues(values); err != nil {
				return "", err
			}
			return "", webauth.Refusal("Log drain is not enabled on this server.")
		}
	}
	settings, err := p.Settings()
	if err != nil {
		return "", err
	}
	if values.Get("isRawComposeDeploymentEnabled") == true && !settings.IsRawComposeDeploymentEnabled &&
		(apiwrite.Bool(p.Record.Get("is_http_basic_auth_enabled")) || p.Record.Text("ip_allowlist") != "") {
		return "", webauth.Refusal("Raw Compose deployment does not support HTTP basic authentication and the IP allowlist. Remove them on the General page first, and add the proxy labels to the Compose file.")
	}
	before := advancedForm(apiwrite.Int(p.Record.Raw("max_restart_count")), settings)
	reset := false
	for _, name := range []string{"isForceHttpsEnabled", "isGzipEnabled", "isStripprefixEnabled"} {
		reset = reset || before.Get(name) != values.Get(name)
	}
	if settings.IsRawComposeDeploymentEnabled {
		err = p.prepareRawCompose()
	} else {
		_, err = p.parseCompose()
	}
	if err != nil {
		return "", err
	}
	if err := p.saveAdvancedValues(values); err != nil {
		return "", err
	}
	if reset {
		err = p.resetLabels()
	}
	return "Settings saved.", err
}

func saveGPU(p *Page) (string, error) {
	values, err := p.advancedValues(false)
	if err != nil {
		return "", err
	}
	settings, err := p.Settings()
	if err != nil {
		return "", err
	}
	count, ids, options := values.Get("gpuCount"), values.Get("gpuDeviceIds"), values.Get("gpuOptions")
	changed := func(value any, stored *string) bool { return !reflect.DeepEqual(value, phpvalue.Nullable(stored)) }
	switch {
	case (changed(count, settings.GPUCount) || changed(ids, settings.GPUDeviceIDs)) && !apiwrite.Blank(count) && !apiwrite.Blank(ids):
		return "", webauth.Refusal("You cannot set both GPU count and GPU device IDs.")
	case changed(count, settings.GPUCount) && !apiwrite.Blank(count) && phpvalue.IsArray(count):
		return "", webauth.Refusal("trim(): Argument #1 ($string) must be of type string, array given")
	case changed(count, settings.GPUCount) && !apiwrite.Blank(count) && !apiwrite.Regex(`/^(all|\d+)$/`).Match(phpvalue.StrTrim(apiwrite.String(count))):
		return "", webauth.Refusal(`GPU count must be a number or "all".`)
	case changed(options, settings.GPUOptions) && options != nil && !phpvalue.IsArray(options) && !application.ValidGPUOptions(apiwrite.String(options)):
		return "", webauth.Refusal("GPU options must be key=value pairs (one per line) or a YAML mapping.")
	}
	if values, err = p.advancedValues(true); err != nil {
		return "", err
	}
	return "Settings saved.", p.saveAdvancedValues(values)
}

func (p *Page) saveName(field, used, saved string) (string, error) {
	value := p.Form().Get(field)
	if phpvalue.IsArray(value) {
		return "", arrayAsText
	}
	name, text := any(nil), apiwrite.String(value)
	if slug := php.Slug(text); field == "customInternalName" && text != "" || apiwrite.Bool(slug) {
		name = slug
	}
	if name != nil && name != "" {
		if taken, err := p.nameInUse(name.(string)); err != nil || taken {
			return "", cmp.Or[error](err, webauth.Refusal(used))
		}
	}
	values, err := p.advancedValues(true, field, name)
	if err != nil {
		return "", err
	}
	return saved, p.saveAdvancedValues(values)
}

func saveCustomName(p *Page) (string, error) {
	return p.saveName("customInternalName", nameInUse, "Custom name saved.")
}

func saveNamePrefix(p *Page) (string, error) {
	return p.saveName("customContainerNamePrefix", prefixInUse, "Container name prefix saved.")
}

func saveResolver(p *Page) (string, error) {
	in := p.Form()
	if phpvalue.IsArray(in.Get("certificateResolverMode")) {
		return "", arrayAsText
	}
	mode := in.Text("certificateResolverMode")
	values := apiwrite.M("certificateResolverMode", mode, "certificateResolverName", in.Get("certificateResolverName"))
	rules := []apiwrite.FieldRules{apiwrite.F("certificateResolverMode", "required|in:server,none,custom")}
	if mode == "custom" {
		rules = append(rules, apiwrite.F("certificateResolverName", "required|string|max:255", "regex:/^[A-Za-z0-9_-]+$/", "not_in:none"))
	}
	if errs := (apiwrite.Input{Map: values}).Validate(apiwrite.Messages{
		"certificateResolverName.regex":    "The resolver name may only contain letters, numbers, hyphens, and underscores.",
		"certificateResolverName.not_in":   `Choose "None" instead of a custom resolver named "none".`,
		"certificateResolverName.required": "The resolver name field is required.",
		"certificateResolverName.string":   "The resolver name field must be a string.",
		"certificateResolverName.max":      "The resolver name field must not be greater than 255 characters.",
	}, rules...); errs.Any() {
		return "", webauth.Errors(errs)
	}
	stored := any(nil)
	switch mode {
	case "none":
		stored = "none"
	case "custom":
		stored = values.Get("certificateResolverName")
	}
	settings, err := p.Settings()
	if err != nil {
		return "", err
	}
	changed := phpvalue.Nullable(settings.TraefikCertificateResolver) != stored
	if err := p.saveAdvancedSettings("traefik_certificate_resolver", stored); err != nil {
		return "", err
	}
	if changed {
		err = p.resetLabels()
	}
	return "Certificate resolver saved.", err
}

func saveGracePeriod(p *Page) (string, error) {
	value := p.Form().Get("stopGracePeriod")
	if value == "" {
		value = nil
	}
	if errs := (apiwrite.Input{Map: apiwrite.M("stopGracePeriod", value)}).Validate(nil, apiwrite.F("stopGracePeriod", "nullable|integer|min:1|max:3600")); errs.Any() {
		return "", webauth.Errors(errs)
	}
	if value != nil {
		value = apiwrite.Int(value)
	}
	return "Stop grace period updated.", p.saveAdvancedSettings("stop_grace_period", value)
}

func saveDrain(p *Page) (string, error) {
	value := p.Form().Get("rollingUpdateDrainSeconds")
	messages := apiwrite.Messages{}
	for rule, text := range map[string]string{"required": "is required.", "integer": "must be an integer.", "min": "must be at least 0.", "max": "must not be greater than 300."} {
		messages["rollingUpdateDrainSeconds."+rule] = "The rolling update drain time field " + text
	}
	if errs := (apiwrite.Input{Map: apiwrite.M("rollingUpdateDrainSeconds", value)}).Validate(messages, apiwrite.F("rollingUpdateDrainSeconds", "required|integer|min:0|max:300")); errs.Any() {
		return "", webauth.Errors(errs)
	}
	return "Rolling update drain time updated.", p.saveAdvancedSettings("rolling_update_drain_seconds", apiwrite.Int(value))
}

func saveRestartLimit(p *Page) (string, error) {
	value := p.Form().Get("maxRestartCount")
	if errs := (apiwrite.Input{Map: apiwrite.M("maxRestartCount", value)}).Validate(nil, apiwrite.F("maxRestartCount", "required|integer|min:0")); errs.Any() {
		return "", webauth.Refusal(errs.Summary())
	}
	if err := p.set(p.Record, "max_restart_count", apiwrite.Int(value)); err != nil {
		return "", err
	}
	return "Max restart count saved.", p.save(p.Record)
}

// refreshGPUs is RefreshApplicationGpus. It needs access to every server of the application.
func refreshGPUs(p *Page) (string, error) {
	hosts, err := p.maintenanceHosts()
	if err != nil {
		return "", err
	}
	for _, host := range hosts {
		if allowed, err := p.updatesServer(host.ID); err != nil || !allowed {
			return "", cmp.Or[error](err, webauth.Forbidden)
		}
	}
	hosts = slices.DeleteFunc(hosts, func(h *Host) bool { return !h.Functional })
	if len(hosts) == 0 {
		return "", webauth.Refusal("Validate the server connection before you refresh GPUs.")
	}
	if err := p.Unit.Commit(); err != nil {
		return "", err
	}
	var failed []string
	for _, host := range hosts {
		found, err := p.readServerDetails(host.ID)
		if err != nil {
			log.Printf("cannot read the details of server %d: %v", host.ID, err)
		}
		if err != nil || !found {
			failed = append(failed, host.Name)
		}
	}
	if len(failed) > 0 {
		return "", webauth.Refusal("Could not collect GPUs from " + strings.Join(failed, ", ") + ". Check the application logs for the remote command output.")
	}
	return "GPUs refreshed.", p.Unit.Ctx.Err()
}

// readServerDetails is $server->gatherServerMetadata(). found is false when the server gave no details.
func (p *Page) readServerDetails(id int64) (found bool, err error) {
	env, err := servers.Env(p.Unit)
	if err != nil {
		return false, err
	}
	server, err := serverstate.Load(p.Unit.Ctx, env.DB, id)
	if err != nil {
		return false, err
	}
	// Load would lock the row, and the change of the details has its own transaction.
	before, err := p.Unit.List("server", "id", "id=$1", id)
	if err != nil || len(before) == 0 {
		return false, err
	}
	start := env.Now().Truncate(time.Second)
	if err := (serversetup.Setup{Env: env, Server: server}).SaveMetadata(p.Unit.Ctx); err != nil {
		return false, err
	}
	after, err := p.Unit.List("server", "id", "id=$1", id)
	if err != nil || len(after) == 0 {
		return false, err
	}
	details, _ := after[0].Get("server_metadata").(*apiwrite.Map)
	collected, err := time.Parse("2006-01-02T15:04:05-07:00", apiwrite.String(details.Get("collected_at")))
	if err != nil || collected.Before(start) {
		return false, nil
	}
	return true, p.Unit.AuditUpdated(before[0], after[0])
}
