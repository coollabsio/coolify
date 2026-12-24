package apiwriteapps

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
)

const buildPacks = "in:nixpacks,static,dockerfile,dockercompose,railpack"

var ipv6Host = apiwrite.Regex(`/^(?:\[[0-9a-fA-F:.]+\]|[0-9a-fA-F:.]+)$/`)

// sharedRules is sharedDataApplications(). app is nil for a new application.
func sharedRules(app *apiwrite.Record) []apiwrite.FieldRules {
	f, call := apiwrite.F, apiwrite.RulesOf
	command := call("shellSafeCommandRules()")
	container := call("containerNameRules()")
	path := call("filePathRules()")
	directory := call("directoryPathRules()")
	rules := []apiwrite.FieldRules{
		f("git_repository", "string"),
		f("git_branch", "string", apiwrite.GitBranch),
		f("git_https_username", "string|nullable|max:255", `regex:/^[^:\r\n]*$/`),
		f("git_https_password", "string|nullable|max:2048", `regex:/^[^\r\n]*$/`),
		f("build_pack", buildPacks),
	}
	for _, name := range []string{"is_static", "is_spa", "is_auto_deploy_enabled", "is_force_https_enabled", "is_preview_deployments_enabled", "use_build_secrets",
		"is_git_submodules_enabled", "is_git_lfs_enabled", "is_git_shallow_clone_enabled", "is_auto_cancel_queued_deployments_enabled",
		"is_auto_cancel_building_deployments_enabled", "disable_build_cache", "inject_build_args_to_dockerfile", "include_source_commit_in_build",
		"include_network_hosts_in_build", "is_env_sorting_enabled", "redact_all_env_values_in_logs", "include_coolify_default_variables",
		"is_pr_deployments_public_enabled", "is_pr_deployments_public_approval_required", "use_production_values_in_previews", "is_gzip_enabled",
		"is_stripprefix_enabled", "is_permanent_redirect_enabled"} {
		rules = append(rules, f(name, "boolean"))
	}
	secret := func(provider string) apiwrite.FieldRules {
		field := "manual_webhook_secret_" + provider
		var current any
		if app != nil {
			current = app.Get(field)
		}
		return f(field, "nullable|string", apiwrite.ManualWebhookSecret(current))
	}
	return append(rules,
		f("ip_allowlist", "nullable|string", apiwrite.IPAllowlist),
		f("traefik_certificate_resolver", "nullable|string|max:255", `regex:/^[A-Za-z0-9_-]+$/`),
		f("is_container_label_readonly_enabled", "boolean"),
		f("is_raw_compose_deployment_enabled", "boolean"),
		f("is_log_drain_enabled", "boolean"),
		f("is_gpu_enabled", "boolean"),
		f("gpu_driver", "string"),
		f("gpu_count", "string|nullable", `regex:/^(all|\d+)$/`),
		f("gpu_device_ids", "string|nullable"),
		f("gpu_options", "string|nullable", gpuOptions),
		f("is_consistent_container_name_enabled", "boolean"),
		f("is_image_scan_enabled", "boolean"),
		f("custom_internal_name", "nullable", container),
		f("custom_container_name_prefix", "string|nullable|max:30"),
		f("preview_url_template", "string"),
		f("max_restart_count", "integer|min:0"),
		f("stop_grace_period", "nullable|integer|min:1|max:3600"),
		f("rolling_update_drain_seconds", "integer|min:0|max:300"),
		f("docker_images_to_keep", "integer|min:0|max:100"),
		f("static_image", "in:nginx:alpine"),
		f("domains", call("applicationDomainRules()")),
		f("noindex_domains", "array|nullable"),
		f("noindex_domains.*", "string"),
		f("redirect", "in:both,www,non-www"),
		f("git_commit_sha", "string", `regex:/^[a-zA-Z0-9][a-zA-Z0-9._\-\/]*$/`),
		f("docker_registry_image_name", call("dockerImageNameRules()")),
		f("docker_registry_image_tag", call("dockerImageTagRules()")),
		f("install_command", command),
		f("build_command", command),
		f("start_command", command),
		f("ports_exposes", call("exposedPortsRules()")),
		f("ports_mappings", call("portMappingRules()")),
		f("custom_network_aliases", "string|nullable"),
		f("replicas", "integer|min:1|max:20"),
		f("load_balancer_strategy", "in:round_robin,least_connections,least_time,client_ip"),
		f("is_sticky_session_enabled", "boolean"),
		f("sticky_session_cookie_name", "string", `regex:/^[a-z][a-z0-9_-]{0,63}$/`),
		f("sticky_session_max_age", "integer|nullable|min:60|max:31536000"),
		f("base_directory", directory),
		f("publish_directory", directory),
		f("health_check_enabled", "boolean"),
		f("health_check_type", "string|in:http,cmd"),
		f("health_check_command", "nullable|string|max:1000", `regex:/^[a-zA-Z0-9 \-_.\/:=@,+]+$/`),
		f("health_check_path", "string", `regex:#^[a-zA-Z0-9/\-_.~%,;]+$#`),
		f("health_check_port", "integer|nullable|min:1|max:65535"),
		f("health_check_host", "string", healthCheckHost),
		f("health_check_method", "string|in:GET,HEAD,POST,OPTIONS"),
		f("health_check_return_code", "integer|between:100,599"),
		f("health_check_scheme", "string|in:http,https"),
		f("health_check_response_text", "string|nullable|max:255", `not_regex:/[\x00-\x1F\x7F]/`),
		f("health_check_interval", "numeric"),
		f("health_check_timeout", "numeric"),
		f("health_check_retries", "numeric"),
		f("health_check_start_period", "numeric"),
		f("limits_memory", "string"),
		f("limits_memory_swap", "string"),
		f("limits_memory_swappiness", "numeric"),
		f("limits_memory_reservation", "string"),
		f("limits_cpus", call("cpuLimitRules()")),
		f("limits_cpuset", "nullable", call("cpusetRules()")),
		f("limits_cpu_shares", "numeric"),
		f("custom_labels", "string|nullable"),
		f("custom_docker_run_options", call("shellSafeCommandRules(2000)")),
		f("custom_docker_build_options", "nullable|string", apiwrite.ValidDockerBuildOptions),
		f("post_deployment_command", "string|nullable"),
		f("post_deployment_command_container", container),
		f("pre_deployment_command", "string|nullable"),
		f("pre_deployment_command_container", container),
		secret("github"), secret("gitlab"), secret("bitbucket"), secret("gitea"),
		f("dockerfile_location", path),
		f("dockerfile_target_build", call("dockerTargetRules()")),
		f("docker_compose_location", path),
		f("docker_compose", "string|nullable"),
		f("docker_compose_domains", "array|nullable"),
		f("docker_compose_custom_start_command", command),
		f("docker_compose_custom_build_command", command),
		f("is_container_label_escape_enabled", "boolean"),
		f("is_preserve_repository_enabled", "boolean"),
		f("http_basic_auth_hash_algorithm", "in:bcrypt,argon2id"),
		f("http_basic_auth_bcrypt_cost", "integer|min:4|max:14"),
		f("http_basic_auth_argon2id_memory_cost", "integer|min:8192|max:262144"),
		f("http_basic_auth_argon2id_time_cost", "integer|min:1|max:12"),
	)
}

// merge is array_merge($rules, $more): a rule replaces the one with its name in place.
func merge(rules []apiwrite.FieldRules, more ...apiwrite.FieldRules) []apiwrite.FieldRules {
	for _, rule := range more {
		i := slices.IndexFunc(rules, func(r apiwrite.FieldRules) bool { return r.Name == rule.Name })
		if i < 0 {
			rules = append(rules, rule)
			continue
		}
		rules[i] = rule
	}
	return rules
}

var composeDomainMessages = apiwrite.Messages{
	"docker_compose_domains.*.array": "An item in the docker_compose_domains array has invalid fields. Only name, domain, and redirect fields are supported.",
}

func composeDomainRules() []apiwrite.FieldRules {
	return []apiwrite.FieldRules{
		apiwrite.F("docker_compose_domains", "array|nullable"),
		apiwrite.F("docker_compose_domains.*", "array:name,domain,redirect"),
		apiwrite.F("docker_compose_domains.*.name", "string|required"),
		apiwrite.F("docker_compose_domains.*.domain", apiwrite.RulesOf("applicationDomainRules()")),
		apiwrite.F("docker_compose_domains.*.redirect", "nullable|string|in:www,non-www,both"),
	}
}

func healthCheckHost(_ *apiwrite.Validation, _ string, value any) []string {
	host, ok := value.(string)
	if ok && (apiwrite.Regex(`/^[a-zA-Z0-9.\-_]+$/`).Match(host) || ipv6Host.Match(host) && isIPv6(host)) {
		return nil
	}
	return []string{"The health check host must be a hostname or an IP address."}
}

// gpuOptions accepts what ApplicationSetting::parseGpuOptions() can read.
func gpuOptions(_ *apiwrite.Validation, _ string, value any) []string {
	invalid := []string{"The gpu_options must be key=value pairs or a YAML mapping."}
	text := php.StrTrim(apiwrite.String(value))
	if text == "" {
		return nil
	}
	document, err := compose.ParseDocument(text)
	if mapping, ok := document.(*php.Array); err == nil && ok && !mapping.IsList() {
		if slices.ContainsFunc(mapping.Values(), func(item any) bool { return !php.IsScalar(item) }) {
			return invalid
		}
		return nil
	}
	for _, pair := range lineBreak.Split(text, -1) {
		if pair = php.StrTrim(pair); pair == "" {
			continue
		}
		if key, _, found := strings.Cut(pair, "="); !found || php.StrTrim(key) == "" {
			return invalid
		}
	}
	return nil
}
