package servertransfer

import (
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/logdrain"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/models"
)

const legacyUnknownHostStatus = 503 // Server::LEGACY_UNKNOWN_HOST_STATUS

func (i *importer) importServer(payload *apiwrite.Map, key *apiwrite.Record) {
	name := payload.Get("name")
	if !apiwrite.Bool(name) {
		name = must(apiwrite.RandomName())
	}
	server := i.New("server")
	values := fields(payload, "description", "ip", "hetzner_server_id", "vultr_instance_id", "digitalocean_droplet_id", "hostinger_virtual_machine_id",
		"proxy_error_page", "detected_traefik_version", "swarm_cluster") // The proxy keeps running, and its default redirect file depends on the version.
	values.Set("name", name)
	values.Set("port", apiwrite.Int(payload.Get("port")))
	values.Set("user", or(payload.Get("user"), "root"))
	values.Set("private_key_id", key.ID())
	values.Set("team_id", i.Team)
	values.Set("cloud_provider_token_id", nil)
	if token := i.made["cloud_provider_token"][apiwrite.String(payload.Get("cloud_provider_token_uuid"))]; token != nil {
		values.Set("cloud_provider_token_id", token.ID())
	}
	values.Set("uuid", i.freeUUID("server", i.wanted(payload), 0))
	check1(server.Fill(values))

	sent := asMap(payload.Get("proxy"))
	// A bundle of an older Coolify has no status for unknown hosts: keep the status of the source.
	if sent.Get("unknown_host_status") == nil {
		sent.Set("unknown_host_status", int64(legacyUnknownHostStatus))
	}
	proxy := apiwrite.ServerProxy(server)
	for _, name := range sent.Keys() {
		proxy.SetPath(name, sent.Get(name))
	}
	check1(server.Set("proxy", proxy))
	check1(i.Save(server))
	i.importSettings(must(i.ServerSettings(server.ID())), payload)
	i.server = must(models.Find[models.Server](i.Ctx, server.ID()))
}

func (i *importer) importSettings(settings *apiwrite.Record, payload *apiwrite.Map) {
	if settings == nil {
		return
	}
	role, _ := payload.Get("server_role").(string)
	if !slices.Contains([]string{"deployment", "build", "both"}, role) {
		role = "both"
		if flag(payload, "is_build_server", false) {
			role = "build"
		}
	}
	check1(settings.Set("server_role", role))
	check1(settings.Set("is_build_server", role == "build"))
	check1(i.Save(settings))

	if sent := get(payload, "settings", []any{}); phpvalue.IsArray(sent) {
		// Bundles of older instances have a flag and columns for each log drain.
		values := logdrain.ConvertLegacy(asMap(sent))
		safe := onlyFillable("server_setting", values)
		for _, field := range notImported {
			safe.Delete(field)
		}
		check1(settings.Fill(safe))
		// The pinned host key moves with the server, so this instance does not trust a new key on its first connection.
		hostKey := remote.NormalizeHostKeys(apiwrite.String(values.Get("ssh_host_key")))
		pinned := apiwrite.M("ssh_host_key", nil, "ssh_host_key_source", nil, "ssh_host_key_trusted_at", nil)
		if hostKey != "" {
			pinned = apiwrite.M("ssh_host_key", hostKey, "ssh_host_key_source", "transfer", "ssh_host_key_trusted_at", values.Get("ssh_host_key_trusted_at"))
		}
		check1(settings.Fill(pinned))
		check1(settings.Set("is_ssh_host_key_check_disabled", flag(values, "is_ssh_host_key_check_disabled", false)))
		check1(settings.Set("is_ssh_host_key_check_enforced", flag(values, "is_ssh_host_key_check_enforced", false)))
		check1(settings.Set("cloudflare_tunnel_integration_token_id", i.tokenID(values.Get("cloudflare_tunnel_integration_token_uuid"),
			"The Cloudflare tunnel of this server: its Cloudflare API token was not found on this instance; select it again in the Cloudflare tunnel settings.")))
		check1(settings.Set("force_disabled", true)) // Until the claim.
		check1(settings.Set("is_sentinel_enabled", false))
	} else if !i.Adopt {
		return
	}
	// The validation after the claim makes the server usable.
	check1(settings.Set("is_reachable", false))
	check1(settings.Set("is_usable", false))
	check1(i.Save(settings))
}

// notImported are fillable settings that belong to the source instance, or are the health of the server.
var notImported = []string{"id", "server_id", "created_at", "updated_at", "is_reachable", "is_usable", "force_disabled", "sentinel_token", "sentinel_custom_url",
	"cloudflare_tunnel_integration_token_id", "cloudflare_tunnel_integration_token_uuid", "patch_check_result", "patch_check_error", "patch_checked_at",
	"auto_security_updates_last_run", "image_candidate_scans_today", "image_candidate_scans_date", "ssh_host_key_pending"}

// importDestinations uses the default destination that the new server got, and removes it when the bundle has none of its type.
func (i *importer) importDestinations(sent []any) {
	existing := map[string][]*apiwrite.Record{}
	for _, kind := range []string{"standalone_docker", "swarm_docker"} {
		existing[kind] = must(i.List(kind, "id", "server_id=$1", i.server.ID))
	}
	if len(sent) == 0 {
		if model := first(slices.Concat(existing["standalone_docker"], existing["swarm_docker"])); model != nil {
			i.destinations = []destination{{model.UUID(), model}}
			i.created.Set("destinations", int64(1))
		}
		return
	}
	for _, value := range sent {
		payload := asMap(value)
		kind, fallback := "standalone_docker", "coolify"
		if payload.Get("type") == "swarm" {
			kind, fallback = "swarm_docker", "coolify-overlay"
		}
		original := apiwrite.String(payload.Get("uuid"))
		uuid := original
		if !i.Preserve || uuid == "" {
			uuid = must(apiwrite.NewPublicID())
		}
		var model *apiwrite.Record
		if len(existing[kind]) > 0 {
			model, existing[kind] = existing[kind][0], existing[kind][1:]
			if free := i.freeUUID(kind, uuid, model.ID()); free != uuid {
				uuid = model.UUID()
			}
			check1(model.Fill(apiwrite.M("uuid", uuid, "name", or(payload.Get("name"), model.Get("name")), "network", or(payload.Get("network"), model.Get("network")))))
		} else {
			model = i.New(kind)
			check1(model.Fill(apiwrite.M("uuid", i.freeUUID(kind, uuid, 0), "name", or(payload.Get("name"), fallback), "network", or(payload.Get("network"), fallback),
				"server_id", i.server.ID)))
		}
		check1(i.SaveQuietly(model))
		if original == "" {
			original = model.UUID()
		}
		if at := slices.IndexFunc(i.destinations, func(d destination) bool { return d.uuid == original }); at >= 0 {
			i.destinations[at].record = model
		} else {
			i.destinations = append(i.destinations, destination{original, model})
		}
	}
	for _, model := range slices.Concat(existing["standalone_docker"], existing["swarm_docker"]) {
		check1(i.DeleteWithoutEvents(model))
	}
	i.created.Set("destinations", int64(len(i.destinations)))
}

// destination is the imported destination of a resource. A resource without one goes to the first.
func (i *importer) destination(uuid any) *apiwrite.Record {
	for _, d := range i.destinations {
		if d.uuid == apiwrite.String(uuid) {
			return d.record
		}
	}
	if len(i.destinations) == 0 {
		panic(stop{Problem("No destination available for imported resource.")})
	}
	return i.destinations[0].record
}

// gitApp finds a Git source: an imported one, a system-wide one of this instance, or one of the team.
func (i *importer) gitApp(kind, uuid string) *apiwrite.Record {
	if app := i.made[kind][uuid]; app != nil {
		return app
	}
	if app := i.find(kind, "uuid=$1 AND is_system_wide", uuid); app != nil {
		return app
	}
	return i.find(kind, "uuid=$1 AND team_id=$2", uuid, i.Team)
}

// runnerConfig imports the GitHub runner settings disabled: enabled ones make this instance remove every runner
// container on the server that it does not know, also those that the source started.
func (i *importer) runnerConfig(value any) {
	if !phpvalue.IsArray(value) {
		return
	}
	payload := asMap(value)
	var app *apiwrite.Record
	if uuid := apiwrite.String(payload.Get("github_app_uuid")); uuid != "" {
		app = i.gitApp("github_app", uuid)
	}
	if app == nil {
		i.warn("The GitHub runner settings of this server were not imported, because their GitHub App was not found on this instance. Set up GitHub runners on the server again.")
		return
	}
	if errs := (apiwrite.Input{Map: payload}).Validate(nil,
		apiwrite.F("labels", "required|array|min:1"),
		apiwrite.F("labels.*", "string", `regex:/\A[a-z0-9][a-z0-9._-]{0,99}\z/`),
		apiwrite.F("max_runners", "required|integer|min:1|max:32"),
		apiwrite.F("docker_mode", "required|in:dind,sysbox,none"),
		apiwrite.F("runner_image", "nullable|string|max:255", apiwrite.RuleFunc(apiwrite.DockerImageFormat)),
		apiwrite.F("cpu_limit", "nullable|string", `regex:/\A\d+(\.\d+)?\z/`),
		apiwrite.F("memory_limit", "nullable|string", `regex:/\A\d+[bkmg]?\z/i`),
		apiwrite.F("capacity_wait_timeout", "required|integer|min:1|max:1440"),
		apiwrite.F("idle_timeout", "required|integer|min:1|max:1440"),
		apiwrite.F("job_timeout", "required|integer|min:1|max:7200"),
	); errs.Any() {
		i.warn("The GitHub runner settings of this server were not imported, because they are not valid: %s Set up GitHub runners on the server again.", errs.First())
		return
	}
	config := i.New("github_runner_config")
	values := fields(payload, "docker_mode", "runner_image", "cpu_limit", "memory_limit")
	values.Set("server_id", i.server.ID)
	values.Set("github_app_id", app.ID())
	values.Set("labels", phpvalue.ArrayItems(payload.Get("labels")))
	values.Set("is_enabled", false)
	values.Set("is_dedicated", flag(payload, "is_dedicated", false))
	values.Set("allow_pull_requests", flag(payload, "allow_pull_requests", false))
	for _, limit := range []string{"max_runners", "capacity_wait_timeout", "idle_timeout", "job_timeout"} {
		values.Set(limit, apiwrite.Int(payload.Get(limit)))
	}
	check1(config.Fill(values))
	check1(config.Set("uuid", i.freeUUID("github_runner_config", i.wanted(payload), 0)))
	check1(i.Save(config))
}

// sharedVariables adds the shared variables of one server, project or environment that it does not have yet. The column
// is the one of the scope.
func (i *importer) sharedVariables(list any, kind, column string, id int64) {
	for _, value := range phpvalue.ArrayItems(list) {
		variable := asMap(value)
		if kind != "server" && variable.Get("key") != nil &&
			must(models.Exists[models.SharedEnvironmentVariable](i.Ctx, "type=$1 AND "+sqltext.Name(column)+"=$2 AND key=$3", kind, id, apiwrite.String(variable.Get("key")))) {
			continue
		}
		i.sharedVariable(variable, kind, column, id)
	}
}

// teamVariables keeps the value of a team variable that exists on this instance.
func (i *importer) teamVariables(list []any) {
	for _, value := range list {
		variable := asMap(value)
		key := apiwrite.String(variable.Get("key"))
		if must(models.ExistsOwned[models.SharedEnvironmentVariable](i.Ctx, i.Team, "type='team' AND key=$2", key)) {
			i.warn("Team shared variable %s already exists on this instance. It keeps its value here, which can differ from the value on the source instance.", key)
			continue
		}
		i.sharedVariable(variable, "team", "team_id", i.Team)
	}
}

// sharedVariable keeps the name as it is. The mutator refuses names that only older versions accepted, such as my-var.
func (i *importer) sharedVariable(variable *apiwrite.Map, kind, column string, id int64) {
	shared := i.New("shared_environment_variable")
	shared.SetRaw("key", apiwrite.String(variable.Get("key")))
	check1(shared.Fill(apiwrite.M("value", variable.Get("value"), "is_multiline", flag(variable, "is_multiline", false), "is_literal", flag(variable, "is_literal", false),
		"is_shown_once", flag(variable, "is_shown_once", false), "comment", variable.Get("comment"), "type", kind, "team_id", i.Team, column, id)))
	check1(i.Save(shared))
}

func (i *importer) project(payload *apiwrite.Map) {
	uuid := i.wanted(payload)
	project := must(models.FirstOwned[models.Project](i.Ctx, i.Team, "id", "uuid=$2", uuid))
	if project == nil {
		name := payload.Get("name")
		if !apiwrite.Bool(name) {
			name = must(apiwrite.RandomName())
		}
		project = must(models.Create[models.Project](i.Ctx, apiwrite.M("uuid", i.freeUUID("project", uuid, 0), "name", name, "description", payload.Get("description"), "team_id", i.Team)))
		i.count("projects", 1)
	}
	i.sharedVariables(payload.Get("shared_environment_variables"), "project", "project_id", project.ID)
	// An icon that the project already has on this instance is kept.
	if icon := payload.Get("icon"); phpvalue.IsArray(icon) && !apiwrite.Filled(phpvalue.OrEmpty(project.IconPath)) {
		i.icons = append(i.icons, projectIcon{project, asMap(icon)})
	}
	for _, sent := range phpvalue.ArrayItems(payload.Get("environments")) {
		payload := asMap(sent)
		environment := i.environment(payload, project)
		i.restoreGrants(apiwrite.String(payload.Get("uuid")), environment.ID)
		for _, application := range phpvalue.ArrayItems(payload.Get("applications")) {
			i.application(asMap(application), environment)
		}
		for _, database := range phpvalue.ArrayItems(payload.Get("databases")) {
			i.database(asMap(database), environment)
		}
		for _, service := range phpvalue.ArrayItems(payload.Get("services")) {
			i.service(asMap(service), environment)
		}
		i.canvasPositions(asMap(payload.Get("canvas_positions")), environment)
		i.resourceLinks(phpvalue.ArrayItems(payload.Get("resource_links")), environment)
	}
}

func (i *importer) environment(payload *apiwrite.Map, project *models.Project) *models.Environment {
	uuid, name := i.wanted(payload), apiwrite.String(get(payload, "name", "production"))
	environment := must(models.First[models.Environment](i.Ctx, "id", "uuid=$1 AND project_id=$2", uuid, project.ID))
	if environment == nil {
		if environment = must(models.First[models.Environment](i.Ctx, "id", "project_id=$1 AND name=$2", project.ID, name)); environment != nil {
			if i.Preserve && i.freeUUID("environment", uuid, 0) == uuid {
				check1(models.Update(i.Ctx, environment, apiwrite.M("uuid", uuid)))
			}
			if apiwrite.Filled(payload.Get("description")) {
				check1(models.Update(i.Ctx, environment, apiwrite.M("description", payload.Get("description"))))
			}
		} else {
			environment = must(models.Create[models.Environment](i.Ctx, apiwrite.M("uuid", i.freeUUID("environment", uuid, 0), "name", name, "description", payload.Get("description"),
				"project_id", project.ID)))
			i.count("environments", 1)
		}
	}
	i.sharedVariables(payload.Get("shared_environment_variables"), "environment", "environment_id", environment.ID)
	return environment
}

// resource is an imported application, database or service of an environment.
func (i *importer) resource(uuid string) *apiwrite.Record {
	for _, group := range []string{"application", "database", "service"} {
		if record := i.made[group][uuid]; record != nil {
			return record
		}
	}
	return nil
}

func (i *importer) canvasPositions(sent *apiwrite.Map, environment *models.Environment) {
	positions, found := asMap(environment.CanvasPositions.Decode()), false
	for _, uuid := range sent.Keys() {
		if resource := i.resource(uuid); resource != nil {
			positions.Set(resource.UUID(), sent.Get(uuid))
			found = true
		}
	}
	if found {
		check1(models.Update(i.Ctx, environment, apiwrite.M("canvas_positions", positions)))
	}
}

// resourceLinks imports the links between two resources of the environment. The user who drew one is a user of the
// source instance, so created_by stays empty.
func (i *importer) resourceLinks(links []any, environment *models.Environment) {
	end := func(value any) *apiwrite.Record {
		kind, _ := phpvalue.At(value, "kind").(string)
		if !slices.Contains([]string{"application", "database", "service"}, kind) {
			return nil
		}
		record := i.made[kind][apiwrite.String(phpvalue.At(value, "uuid"))]
		if record == nil || apiwrite.Int(record.Raw("environment_id")) != environment.ID {
			return nil
		}
		return record
	}
	for _, value := range links {
		link := asMap(value)
		source, target := end(link.Get("source")), end(link.Get("target"))
		if source == nil || target == nil || source.Model.Type == target.Model.Type && source.ID() == target.ID() {
			i.warn("A link between resources on the canvas of environment %s was not imported, because one of its resources was not imported.", environment.Name)
			continue
		}
		if must(models.Exists[models.ResourceLink](i.Ctx, "environment_id=$1 AND source_type=$2 AND source_id=$3 AND target_type=$4 AND target_id=$5", environment.ID, source.Model.Class, source.ID(), target.Model.Class, target.ID())) {
			continue
		}
		var label any
		if text, ok := link.Get("label").(string); ok && phpvalue.StrTrim(text) != "" {
			text = phpvalue.StrTrim(text)
			if utf8.RuneCountInString(text) > 64 {
				text = string([]rune(text)[:64])
			}
			label = text
		}
		i.create("resource_link", i.freeUUID("resource_link", i.wanted(link), 0), apiwrite.M("environment_id", environment.ID, "source_type", source.Model.Class,
			"source_id", source.ID(), "target_type", target.Model.Class, "target_id", target.ID(), "label", label, "created_by", nil))
	}
}

func tagName(value any) string { return strings.ToLower(phpvalue.StrTrim(apiwrite.String(value))) }
