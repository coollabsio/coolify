package apiwriteapps

// createFields are the fields of a request that creates an application, without
// settingFields.
var createFields = []string{
	"project_uuid", "environment_name", "environment_uuid", "server_uuid", "destination_uuid", "type", "name", "description", "is_static", "is_spa", "is_auto_deploy_enabled",
	"is_force_https_enabled", "is_preview_deployments_enabled", "domains", "noindex_domains", "git_repository", "git_branch", "git_commit_sha", "git_https_username",
	"git_https_password", "private_key_uuid", "docker_registry_image_name", "docker_registry_image_tag", "build_pack", "install_command", "build_command",
	"start_command", "ports_exposes", "ports_mappings", "custom_network_aliases", "replicas", "base_directory", "publish_directory", "health_check_enabled",
	"health_check_type", "health_check_command", "health_check_path", "health_check_port", "health_check_host", "health_check_method", "health_check_return_code",
	"health_check_scheme", "health_check_response_text", "health_check_interval", "health_check_timeout", "health_check_retries", "health_check_start_period",
	"limits_memory", "limits_memory_swap", "limits_memory_swappiness", "limits_memory_reservation", "limits_cpus", "limits_cpuset", "limits_cpu_shares", "custom_labels",
	"custom_docker_run_options", "custom_docker_build_options", "post_deployment_command", "post_deployment_command_container", "pre_deployment_command",
	"pre_deployment_command_container", "manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea",
	"redirect", "github_app_uuid", "gitea_app_uuid", "instant_deploy", "dockerfile", "dockerfile_location", "dockerfile_target_build", "docker_compose_location",
	"docker_compose_raw", "docker_compose_custom_start_command", "docker_compose_custom_build_command", "docker_compose_domains", "watch_paths", "use_build_server",
	"use_build_secrets", "static_image", "custom_nginx_configuration", "is_http_basic_auth_enabled", "http_basic_auth_username", "http_basic_auth_password",
	"http_basic_auth_hash_algorithm", "http_basic_auth_bcrypt_cost", "http_basic_auth_argon2id_memory_cost", "http_basic_auth_argon2id_time_cost", "ip_allowlist",
	"load_balancer_strategy", "is_sticky_session_enabled", "sticky_session_cookie_name", "sticky_session_max_age", "connect_to_docker_network", "force_domain_override",
	"autogenerate_domain", "is_container_label_escape_enabled", "tags", "is_preserve_repository_enabled", "preview_url_template", "max_restart_count",
}

// updateFields are the same for a change.
var updateFields = []string{
	"name", "description", "is_static", "is_spa", "is_auto_deploy_enabled", "is_force_https_enabled", "is_preview_deployments_enabled", "domains", "noindex_domains",
	"git_repository", "git_branch", "git_commit_sha", "git_https_username", "git_https_password", "docker_registry_image_name", "docker_registry_image_tag",
	"build_pack", "static_image", "install_command", "build_command", "start_command", "ports_exposes", "ports_mappings", "custom_network_aliases", "base_directory",
	"publish_directory", "health_check_enabled", "health_check_type", "health_check_command", "health_check_path", "health_check_port", "health_check_host",
	"health_check_method", "health_check_return_code", "health_check_scheme", "health_check_response_text", "health_check_interval", "health_check_timeout",
	"health_check_retries", "health_check_start_period", "limits_memory", "limits_memory_swap", "limits_memory_swappiness", "limits_memory_reservation", "limits_cpus",
	"limits_cpuset", "limits_cpu_shares", "custom_labels", "custom_docker_run_options", "custom_docker_build_options", "post_deployment_command", "post_deployment_command_container",
	"pre_deployment_command", "pre_deployment_command_container", "watch_paths", "manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket",
	"manual_webhook_secret_gitea", "dockerfile_location", "dockerfile_target_build", "docker_compose_location", "docker_compose_custom_start_command", "docker_compose_custom_build_command",
	"docker_compose_domains", "redirect", "instant_deploy", "use_build_server", "use_build_secrets", "custom_nginx_configuration", "is_http_basic_auth_enabled",
	"http_basic_auth_username", "http_basic_auth_password", "http_basic_auth_hash_algorithm", "http_basic_auth_bcrypt_cost", "http_basic_auth_argon2id_memory_cost",
	"http_basic_auth_argon2id_time_cost", "ip_allowlist", "load_balancer_strategy", "is_sticky_session_enabled", "sticky_session_cookie_name", "sticky_session_max_age",
	"connect_to_docker_network", "force_domain_override", "is_container_label_escape_enabled", "is_preserve_repository_enabled", "preview_url_template", "max_restart_count",
	"replicas", "github_app_uuid", "gitea_app_uuid", "dockerfile",
}

// settingFields are columns of application_settings (APPLICATION_SETTING_FIELDS).
var settingFields = []string{
	"is_git_submodules_enabled", "is_git_lfs_enabled", "is_git_shallow_clone_enabled", "is_auto_cancel_queued_deployments_enabled", "is_auto_cancel_building_deployments_enabled",
	"disable_build_cache", "inject_build_args_to_dockerfile", "include_source_commit_in_build", "include_network_hosts_in_build", "is_env_sorting_enabled",
	"redact_all_env_values_in_logs", "include_coolify_default_variables", "is_pr_deployments_public_enabled", "is_pr_deployments_public_approval_required",
	"use_production_values_in_previews", "stop_grace_period", "rolling_update_drain_seconds", "docker_images_to_keep", "is_gzip_enabled", "is_stripprefix_enabled",
	"is_permanent_redirect_enabled", "traefik_certificate_resolver", "is_container_label_readonly_enabled", "is_raw_compose_deployment_enabled", "is_log_drain_enabled",
	"is_gpu_enabled", "gpu_driver", "gpu_count", "gpu_device_ids", "gpu_options", "is_consistent_container_name_enabled", "custom_internal_name", "custom_container_name_prefix",
	"is_image_scan_enabled",
}

// settingValues are the settingFields that are not boolean.
var settingValues = []string{
	"stop_grace_period", "rolling_update_drain_seconds", "docker_images_to_keep", "traefik_certificate_resolver", "gpu_driver", "gpu_count", "gpu_device_ids",
	"gpu_options", "custom_internal_name", "custom_container_name_prefix",
}

// columnFields are the createFields that fill() writes to the application.
var columnFields = []string{
	"name", "description", "noindex_domains", "git_repository", "git_branch", "git_commit_sha", "git_https_username", "git_https_password", "docker_registry_image_name",
	"docker_registry_image_tag", "build_pack", "install_command", "build_command", "start_command", "ports_exposes", "ports_mappings", "custom_network_aliases",
	"replicas", "base_directory", "publish_directory", "health_check_enabled", "health_check_type", "health_check_command", "health_check_path", "health_check_port",
	"health_check_host", "health_check_method", "health_check_return_code", "health_check_scheme", "health_check_response_text", "health_check_interval",
	"health_check_timeout", "health_check_retries", "health_check_start_period", "limits_memory", "limits_memory_swap", "limits_memory_swappiness", "limits_memory_reservation",
	"limits_cpus", "limits_cpuset", "limits_cpu_shares", "custom_labels", "custom_docker_run_options", "custom_docker_build_options", "post_deployment_command",
	"post_deployment_command_container", "pre_deployment_command", "pre_deployment_command_container", "manual_webhook_secret_github", "manual_webhook_secret_gitlab",
	"manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea", "redirect", "dockerfile", "dockerfile_location", "dockerfile_target_build", "docker_compose_location",
	"docker_compose_custom_start_command", "docker_compose_custom_build_command", "docker_compose_domains", "watch_paths", "static_image", "custom_nginx_configuration",
	"is_http_basic_auth_enabled", "http_basic_auth_username", "http_basic_auth_password", "http_basic_auth_hash_algorithm", "http_basic_auth_bcrypt_cost",
	"http_basic_auth_argon2id_memory_cost", "http_basic_auth_argon2id_time_cost", "ip_allowlist", "load_balancer_strategy", "is_sticky_session_enabled", "sticky_session_cookie_name",
	"sticky_session_max_age", "preview_url_template", "max_restart_count",
}
