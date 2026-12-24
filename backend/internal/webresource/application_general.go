package webresource

import (
	"encoding/base64"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/dns"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webplace"
)

func init() {
	AddSection(Section{Routes: []string{"project.application.configuration"}, Component: "ApplicationGeneral", Props: applicationGeneralProps})
	application := []string{"application"}
	AddAction(application, "general.recommendations.dismiss", Action("update", dismissRecommendation(true)))
	AddAction(application, "general.recommendations.restore", Action("update", dismissRecommendation(false)))
}

func applicationGeneralProps(p *Page) (inertia.Props, error) {
	app := p.Record
	host, err := p.destinationHost()
	if err != nil {
		return nil, err
	}
	if host == nil {
		return nil, &webauth.Abort{Status: http.StatusInternalServerError, Message: string(errNoServer)}
	}
	toasts, err := p.mountToasts()
	if err != nil {
		return nil, err
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	loaded, err := p.app()
	if err != nil {
		return nil, err
	}
	settings, err := p.Settings()
	if err != nil {
		return nil, err
	}
	var labels any
	if update || p.CanIgnoringFile() {
		if labels, err = p.storedLabels(); err != nil {
			return nil, err
		}
		if update && !apiwrite.Bool(labels) && host.Proxy != "NONE" && settings.Raw("is_container_label_readonly_enabled") == true {
			if err := p.generateLabels(); err != nil {
				return nil, err
			}
			if labels, err = p.storedLabels(); err != nil {
				return nil, err
			}
		}
	}
	argon2id := loaded.Server.SupportsArgon2id()
	form, err := p.applicationForm(settings, labels, argon2id)
	if err != nil {
		return nil, err
	}
	domains, build, start := app.Raw("fqdn"), "", ""
	if composePack(app) {
		domains = strings.Join(composeDomains(app), ",")
	}
	if update {
		if build, start, err = p.commandPreviews(settings); err != nil {
			return nil, err
		}
	}
	argonText := "Only supported by the Caddy proxy"
	if argon2id {
		argonText = "Memory-hard, more resistant to cracking"
	} else if host.Proxy == "CADDY" {
		argonText = "Needs Caddy 2.11 or newer on this server"
	}
	facts, err := p.applicationFacts(settings, loaded.Destination)
	if err != nil {
		return nil, err
	}
	file, err := p.configFile(settings)
	if err != nil {
		return nil, err
	}
	upload, err := p.archiveUpload(update)
	if err != nil {
		return nil, err
	}
	open, dismissed, err := p.recommendations()
	if err != nil {
		return nil, err
	}
	builders, fallback, builds, err := p.buildServers(host)
	if err != nil {
		return nil, err
	}
	policy := "If no usable build server is available, the deployment fails."
	if fallback {
		policy = "If no usable build server is available, Coolify builds on the deployment server."
	}
	port, err := p.detectedPort(settings)
	if err != nil {
		return nil, err
	}
	url := func(name string) string { return p.Link("general." + name) }
	return inertia.P(
		"canUpdate", update,
		"mountToasts", toasts,
		"form", form,
		"application", facts,
		"configFile", file,
		"archiveUpload", upload,
		"recommendations", inertia.P("open", p.openRecommendations(open), "dismissed", dismissedRecommendations(dismissed)),
		"dockerBuildOptions", inertia.P("options", "--add-host, --build-arg, --cache-from, --cache-to, --label, --no-cache-filter, --platform, --pull, --shm-size, --ulimit",
			"placeholders", "{{COOLIFY_BRANCH}}, {{COOLIFY_RESOURCE_UUID}}, {{SOURCE_COMMIT}}"),
		"server", inertia.P("isSwarm", host.Swarm, "canBuildApplications", builds, "supportsArgon2id", argon2id, "argon2idDescription", argonText),
		"usesArgon2id", form.Get("httpBasicAuthHashAlgorithm") == "argon2id",
		"hasBuildServers", builders,
		"buildServerFallbackPolicy", policy,
		"publicAccess", publicAccess(domains),
		"detectedPortInfo", port,
		"composeBuildCommandPreview", build,
		"composeStartCommandPreview", start,
		"urls", inertia.P("domains", p.Link("domains"), "save", url("save"), "instantSave", url("instant-save"), "buildPack", url("build-pack"), "nginx", url("nginx"),
			"resetLabels", url("reset-labels"), "loadCompose", url("load-compose"), "internalHostname", url("internal-hostname"),
			"recommendationApply", url("recommendations.apply"), "recommendationDismiss", url("recommendations.dismiss"), "recommendationRestore", url("recommendations.restore"))), nil
}

// storedLabels is Application::parseContainerLabels(): the labels as text. It saves labels that are not encoded once as base64,
// and new labels for stored ones that are not text.
func (p *Page) storedLabels() (any, error) {
	stored := p.Record.Text("custom_labels")
	if !apiwrite.Bool(stored) {
		return nil, nil
	}
	labels, ok := dns.DecodeLabels(stored)
	if !ok {
		if decoded, err := base64.StdEncoding.DecodeString(stored); err == nil && base64.StdEncoding.EncodeToString(decoded) == stored {
			app, err := p.app()
			if err != nil {
				return nil, err
			}
			if labels, err = app.Labels(); err != nil {
				return nil, err
			}
		} else {
			labels = stored
		}
	}
	if err := p.set(p.Record, "custom_labels", base64.StdEncoding.EncodeToString([]byte(labels))); err != nil {
		return nil, err
	}
	return labels, p.save(p.Record)
}

// applicationForm is ReadApplicationGeneralSettings with the fields that the client gets.
func (p *Page) applicationForm(settings *apiwrite.Record, labels any, argon2id bool) (inertia.Props, error) {
	app, secrets := p.Record, p.CanIgnoringFile()
	secret := func(column string) any {
		if !secrets {
			return nil
		}
		return app.Get(column)
	}
	if !secrets {
		labels = nil
	}
	generated := any(nil)
	if secrets {
		var err error
		if generated, err = p.generatedCompose(); err != nil {
			return nil, err
		}
	}
	aliases, err := p.Unit.Attribute(app, "custom_network_aliases")
	if err != nil {
		return nil, err
	}
	location := app.Get("dockerfile_location")
	if location == nil && app.Text("build_pack") == "dockerfile" {
		location = "/Dockerfile"
	}
	nginx := secret("custom_nginx_configuration")
	if nginx != nil {
		nginx = application.CustomNginxConfiguration(app)
	}
	algorithm := "bcrypt"
	if app.Text("http_basic_auth_hash_algorithm") == "argon2id" && argon2id {
		algorithm = "argon2id"
	}
	kind := "dynamic"
	if apiwrite.Bool(settings.Raw("is_static")) {
		if kind = "static"; apiwrite.Bool(settings.Raw("is_spa")) {
			kind = "spa"
		}
	}
	return inertia.P(
		"name", app.Get("name"),
		"description", app.Get("description"),
		"installCommand", secret("install_command"),
		"buildCommand", secret("build_command"),
		"startCommand", secret("start_command"),
		"buildPack", app.Get("build_pack"),
		"staticImage", app.Get("static_image"),
		"baseDirectory", app.Get("base_directory"),
		"publishDirectory", app.Get("publish_directory"),
		"portsExposes", app.Get("ports_exposes"),
		"portsMappings", app.Get("ports_mappings"),
		"customNetworkAliases", aliases,
		"dockerfile", secret("dockerfile"),
		"dockerfileLocation", location,
		"dockerfileTargetBuild", app.Get("dockerfile_target_build"),
		"dockerRegistryImageName", app.Get("docker_registry_image_name"),
		"dockerRegistryImageTag", app.Get("docker_registry_image_tag"),
		"dockerComposeLocation", app.Get("docker_compose_location"),
		"dockerComposeCustomStartCommand", secret("docker_compose_custom_start_command"),
		"dockerComposeCustomBuildCommand", secret("docker_compose_custom_build_command"),
		"customLabels", labels,
		"customDockerRunOptions", secret("custom_docker_run_options"),
		"customDockerBuildOptions", secret("custom_docker_build_options"),
		"preDeploymentCommand", secret("pre_deployment_command"),
		"preDeploymentCommandContainer", app.Get("pre_deployment_command_container"),
		"postDeploymentCommand", secret("post_deployment_command"),
		"postDeploymentCommandContainer", app.Get("post_deployment_command_container"),
		"customNginxConfiguration", nginx,
		"isHttpBasicAuthEnabled", app.Get("is_http_basic_auth_enabled"),
		"httpBasicAuthUsername", app.Get("http_basic_auth_username"),
		"httpBasicAuthPassword", secret("http_basic_auth_password"),
		"httpBasicAuthHashAlgorithm", algorithm,
		"httpBasicAuthBcryptCost", app.Get("http_basic_auth_bcrypt_cost"),
		"httpBasicAuthArgon2idMemoryCost", app.Get("http_basic_auth_argon2id_memory_cost"),
		"httpBasicAuthArgon2idTimeCost", app.Get("http_basic_auth_argon2id_time_cost"),
		"ipAllowlist", app.Get("ip_allowlist"),
		"watchPaths", app.Get("watch_paths"),
		"isStatic", settings.Get("is_static"),
		"isSpa", settings.Get("is_spa"),
		"isBuildServerEnabled", settings.Get("is_build_server_enabled"),
		"isPreserveRepositoryEnabled", settings.Get("is_preserve_repository_enabled"),
		"isContainerLabelEscapeEnabled", settings.Get("is_container_label_escape_enabled"),
		"isContainerLabelReadonlyEnabled", settings.Get("is_container_label_readonly_enabled"),
		"siteType", kind,
		"dockerComposeRaw", secret("docker_compose_raw"),
		"dockerCompose", generated), nil
}

func (p *Page) applicationFacts(settings, destination *apiwrite.Record) (inertia.Props, error) {
	app := p.Record
	flag := func(column string) bool { return apiwrite.Bool(settings.Raw(column)) }
	public, err := p.publicSource()
	if err != nil {
		return nil, err
	}
	more, err := p.Unit.Exists("additional_destinations d JOIN servers s ON s.id=d.server_id WHERE d.application_id=$1 AND s.deleted_at IS NULL", app.ID())
	if err != nil {
		return nil, err
	}
	var version any
	if commit := app.Text("git_commit_sha"); apiwrite.Regex(`/^[0-9a-f]{40}$/`).Match(commit) {
		version = commit[:7]
	}
	pack := app.Text("build_pack")
	return inertia.P(
		"id", app.ID(),
		"fqdn", app.Get("fqdn"),
		"buildPack", app.Get("build_pack"),
		"hasDockerfile", phpvalue.Filled(app.Text("dockerfile")),
		"couldSetBuildCommands", pack == "nixpacks" || pack == "railpack",
		"isStatic", flag("is_static"),
		"isSpa", flag("is_spa"),
		"isContainerLabelReadonlyEnabled", flag("is_container_label_readonly_enabled"),
		"isBuildServerEnabled", flag("is_build_server_enabled"),
		"isRawComposeDeploymentEnabled", flag("is_raw_compose_deployment_enabled"),
		"composeParsingVersion3", apiwrite.Int(app.Raw("compose_parsing_version")) >= 3,
		"supportsWatchPaths", p.gitBased() && !public,
		"hasAdditionalServers", more,
		"network", destination.Get("network"),
		"isArchiveSource", apiwrite.Bool(app.Raw("is_archive_source")),
		"archiveVersion", version), nil
}

// publicSource is Application::is_public_repository().
func (p *Page) publicSource() (bool, error) {
	for _, kind := range []string{"github_app", "gitlab_app", "gitea_app"} {
		if apiwrite.ModelOf(kind).Class != p.Record.Text("source_type") {
			continue
		}
		source, err := webplace.First(p.Unit, kind, "id", "id=$1", p.Record.Raw("source_id"))
		return source != nil && apiwrite.Bool(source.Raw("is_public")), err
	}
	return false, nil
}

func (p *Page) configFile(settings *apiwrite.Record) (inertia.Props, error) {
	link, err := p.configLink()
	if err != nil {
		return nil, err
	}
	branch, url, hint := any(nil), any(nil), false
	if link != nil {
		if link.Text("mode") == "git" {
			branch = link.Get("branch")
		}
		url = p.Path("project.environment.configuration", "project_uuid", p.Project.UUID, "environment_uuid", p.Environment.UUID)
	} else if apiwrite.Bool(settings.Raw("has_unlinked_config_file")) && p.Record.Raw("config_key") == nil {
		linked, err := p.Unit.Exists("environment_config_links WHERE environment_id=$1", p.Environment.ID)
		if err != nil {
			return nil, err
		}
		hint = !linked
	}
	return inertia.P("readonly", link != nil, "readonlyBranch", branch, "configUrl", url, "unlinkedHint", hint), nil
}

func (p *Page) archiveUpload(update bool) (any, error) {
	if !apiwrite.Bool(p.Record.Raw("is_archive_source")) || !update {
		return nil, nil
	}
	if deploy, err := p.Can("deploy"); err != nil || !deploy {
		return nil, err
	}
	s3, err := p.Unit.Exists(`s3_storages s JOIN instance_settings i ON i.upload_s3_storage_id=s.id WHERE i.id=0 AND s.team_id=0 AND s.is_usable AND s.type='s3'`)
	return inertia.P("applicationUuid", p.Record.UUID(), "toS3", s3, "uploadUrl", p.Path("upload.static-archive"),
		"prepareS3Url", p.Link("general.archive.prepare-s3"), "deployUrl", p.Link("general.archive.deploy")), err
}

// buildServers tells whether the team has a usable build server, whether a deployment can build without one, and whether the
// server of the application builds.
func (p *Page) buildServers(host *Host) (found, fallback, builds bool, err error) {
	err = p.Unit.Tx.QueryRowContext(p.Unit.Ctx, `SELECT EXISTS(SELECT 1 FROM servers s JOIN server_settings c ON c.server_id=s.id WHERE s.team_id=$1 AND s.deleted_at IS NULL
 AND c.is_reachable AND c.is_usable AND NOT c.is_swarm_worker AND NOT c.force_disabled AND COALESCE(c.server_role,CASE WHEN c.is_build_server THEN 'build' ELSE 'both' END)='build'
 AND NOT EXISTS(SELECT 1 FROM github_runner_configs r WHERE r.server_id=s.id AND r.is_enabled AND r.is_dedicated)),
 COALESCE((SELECT is_build_server_fallback_enabled FROM teams WHERE id=$1),false),
 COALESCE((SELECT server_role IS NULL OR server_role<>'deployment' FROM server_settings WHERE server_id=$2 LIMIT 1),true)`, p.TeamID, host.ID).Scan(&found, &fallback, &builds)
	return found, fallback, builds, err
}

// publicAccess is the first domain and the count of all domains.
func publicAccess(fqdn any) inertia.Props {
	first, count := any(nil), 0
	if text := apiwrite.String(fqdn); phpvalue.Filled(text) {
		for domain := range strings.SplitSeq(text, ",") {
			domain = php.TrimSpace(domain)
			if apiwrite.Bool(domain) {
				count++
			}
			if first == nil && phpvalue.Filled(domain) {
				first = domain
			}
		}
	}
	return inertia.P("primaryDomain", first, "domainCount", count)
}

// detectedPort is the hint about the PORT variable: ReadApplicationGeneralSettings::detectedPortInfo().
func (p *Page) detectedPort(settings *apiwrite.Record) (any, error) {
	if !apiwrite.Bool(settings.Raw("is_container_label_readonly_enabled")) {
		return nil, nil
	}
	variable, err := webplace.First(p.Unit, "environment_variable", "ctid", "resourceable_type=$1 AND resourceable_id=$2 AND NOT is_preview AND key='PORT'", p.Record.Model.Class, p.Record.ID())
	if err != nil || variable == nil {
		return nil, err
	}
	owner, err := envvars.OwnerOf(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	value, err := owner.RealValue(variable, envvars.Everything)
	if err != nil || value == nil {
		return nil, err
	}
	number, err := strconv.ParseFloat(php.TrimSpace(*value), 64)
	if err != nil || math.IsInf(number, 0) || math.IsNaN(number) || int64(number) == 0 {
		return nil, nil
	}
	port := int64(number)
	exposed := []string{}
	if text := p.Record.Raw("ports_exposes"); text != nil {
		exposed = strings.Split(apiwrite.String(text), ",")
	}
	return inertia.P("port", port, "matches", slices.ContainsFunc(exposed, func(text string) bool { return apiwrite.LooseEqual(port, text) }), "isEmpty", len(exposed) == 0), nil
}

var recommendationTexts = map[string]struct {
	title, fix string
	confirm    bool
}{
	useBuildSecrets: {"Use build secrets", "Turn on build secrets", false},
	useRailpack:     {"Switch from Nixpacks to Railpack", "Switch to Railpack", true},
	useProxyRetry:   {"Retry failed requests on another container", "Update labels", false},
}

func (p *Page) openRecommendations(names []string) []inertia.Props {
	out := []inertia.Props{}
	for _, name := range names {
		text, why, severity := recommendationTexts[name], "", "warning"
		switch name {
		case useBuildSecrets:
			why = "Build-time variables are passed to the build as build arguments. Docker saves their values in the image history, so anyone who can read the image can read them. "
			if image := p.Record.Text("docker_registry_image_name"); phpvalue.Filled(image) {
				severity = "danger"
				why += "This application pushes its image to " + image + ", so the values ship with the image. "
			}
			why += "With build secrets, the values are available only inside RUN instructions, as environment variables. A Dockerfile that uses them in FROM, COPY, WORKDIR, or other instructions gets empty values there."
		case useRailpack:
			why = "Nixpacks is deprecated and is in maintenance mode upstream. We recommend Railpack, the successor of Nixpacks, for new and existing applications." +
				" Railpack reads RAILPACK_* variables and railpack.json, not NIXPACKS_* variables or nixpacks.toml. Check them before you redeploy."
		case useProxyRetry:
			why = "The container labels of this application were made by an older version of Coolify. The current labels tell the proxy to send a request to another container when the connection fails, so a rolling update does not cause failed requests. The fix makes the labels again from the current settings. With Traefik, the next deployment stops the old container at once, without the stop grace period."
		}
		out = append(out, inertia.P("value", name, "title", text.title, "why", why, "severity", severity, "fixLabel", text.fix, "fixNeedsConfirmation", text.confirm))
	}
	return out
}

func dismissedRecommendations(names []string) []inertia.Props {
	out := []inertia.Props{}
	for _, name := range names {
		out = append(out, inertia.P("value", name, "title", recommendationTexts[name].title))
	}
	return out
}

// recommendation is the name in the request.
func (p *Page) recommendation() (string, error) {
	in := p.Form()
	known := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		if _, ok := recommendationTexts[apiwrite.String(value)]; !ok {
			return []string{"The selected recommendation is invalid."}
		}
		return nil
	})
	return in.Text("recommendation"), invalid(in.Validate(nil, apiwrite.F("recommendation", "required|string", known)))
}

// dismissRecommendation is ApplyApplicationRecommendation::setDismissed().
func dismissRecommendation(dismiss bool) func(*Page) (*webauth.Response, error) {
	return func(p *Page) (*webauth.Response, error) {
		name, err := p.recommendation()
		if err != nil {
			return nil, err
		}
		settings, err := p.Settings()
		if err != nil {
			return nil, err
		}
		kept := []any{}
		list, _ := settings.Get("dismissed_recommendations").([]any)
		for _, value := range list {
			if value != any(name) {
				kept = append(kept, value)
			}
		}
		if dismiss {
			kept = append(kept, name)
		}
		if err := p.SaveSettings("dismissed_recommendations", kept); err != nil {
			return nil, err
		}
		return Toasts(p.Context, nil)
	}
}
