package databases

import "app/internal/apiwrite"

// only is $request->only($fields): the present fields, in the order of the list.
func only(in apiwrite.Input, fields []string) *apiwrite.Map {
	out := apiwrite.M()
	for _, name := range fields {
		if in.Has(name) {
			out.Set(name, in.Get(name))
		}
	}
	return out
}

// removeUnnecessaryFields is removeUnnecessaryFieldsFromRequest().
func removeUnnecessaryFields(in apiwrite.Input) {
	in.Delete(
		"project_uuid", "environment_name", "environment_uuid", "destination_uuid", "server_uuid", "type", "domains",
		"instant_deploy", "github_app_uuid", "gitea_app_uuid", "private_key_uuid", "use_build_server", "use_build_secrets",
		"is_static", "is_spa", "is_auto_deploy_enabled", "is_force_https_enabled", "is_preview_deployments_enabled",
		"connect_to_docker_network", "force_domain_override", "autogenerate_domain", "is_container_label_escape_enabled",
		"is_preserve_repository_enabled", "include_source_commit_in_build", "include_network_hosts_in_build",
		"is_git_submodules_enabled", "is_git_lfs_enabled", "is_git_shallow_clone_enabled",
		"is_auto_cancel_queued_deployments_enabled", "is_auto_cancel_building_deployments_enabled", "disable_build_cache",
		"inject_build_args_to_dockerfile", "is_env_sorting_enabled", "redact_all_env_values_in_logs",
		"include_coolify_default_variables", "is_pr_deployments_public_enabled", "is_pr_deployments_public_approval_required",
		"use_production_values_in_previews", "stop_grace_period", "rolling_update_drain_seconds", "docker_images_to_keep",
		"is_gzip_enabled", "is_stripprefix_enabled", "is_permanent_redirect_enabled", "traefik_certificate_resolver",
		"is_container_label_readonly_enabled", "is_raw_compose_deployment_enabled", "is_log_drain_enabled", "is_gpu_enabled",
		"gpu_driver", "gpu_count", "gpu_device_ids", "gpu_options", "is_consistent_container_name_enabled",
		"is_image_scan_enabled", "custom_internal_name", "custom_container_name_prefix", "docker_compose_raw", "tags",
	)
}
