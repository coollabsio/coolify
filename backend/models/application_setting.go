package models

import "time"

// ApplicationSetting is a row of application_settings.
type ApplicationSetting struct {
	ID                                     int64      `db:"id" json:"id"`
	IsStatic                               bool       `db:"is_static" json:"is_static"`
	IsGitSubmodulesEnabled                 bool       `db:"is_git_submodules_enabled" json:"is_git_submodules_enabled"`
	IsGitLfsEnabled                        bool       `db:"is_git_lfs_enabled" json:"is_git_lfs_enabled"`
	IsAutoDeployEnabled                    bool       `db:"is_auto_deploy_enabled" json:"is_auto_deploy_enabled"`
	IsForceHTTPSEnabled                    bool       `db:"is_force_https_enabled" json:"is_force_https_enabled"`
	IsDebugEnabled                         bool       `db:"is_debug_enabled" json:"is_debug_enabled"`
	IsPreviewDeploymentsEnabled            bool       `db:"is_preview_deployments_enabled" json:"is_preview_deployments_enabled"`
	ApplicationID                          int64      `db:"application_id" json:"application_id"`
	CreatedAt                              *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                              *time.Time `db:"updated_at" json:"updated_at"`
	IsLogDrainEnabled                      bool       `db:"is_log_drain_enabled" json:"is_log_drain_enabled"`
	IsGPUEnabled                           bool       `db:"is_gpu_enabled" json:"is_gpu_enabled"`
	GPUDriver                              string     `db:"gpu_driver" json:"gpu_driver"`
	GPUCount                               *string    `db:"gpu_count" json:"gpu_count"`
	GPUDeviceIDs                           *string    `db:"gpu_device_ids" json:"gpu_device_ids"`
	GPUOptions                             *string    `db:"gpu_options" json:"gpu_options"`
	IsIncludeTimestamps                    bool       `db:"is_include_timestamps" json:"is_include_timestamps"`
	IsSwarmOnlyWorkerNodes                 bool       `db:"is_swarm_only_worker_nodes" json:"is_swarm_only_worker_nodes"`
	IsRawComposeDeploymentEnabled          bool       `db:"is_raw_compose_deployment_enabled" json:"is_raw_compose_deployment_enabled"`
	IsBuildServerEnabled                   bool       `db:"is_build_server_enabled" json:"is_build_server_enabled"`
	IsConsistentContainerNameEnabled       bool       `db:"is_consistent_container_name_enabled" json:"is_consistent_container_name_enabled"`
	IsGzipEnabled                          bool       `db:"is_gzip_enabled" json:"is_gzip_enabled"`
	IsStripprefixEnabled                   bool       `db:"is_stripprefix_enabled" json:"is_stripprefix_enabled"`
	ConnectToDockerNetwork                 bool       `db:"connect_to_docker_network" json:"connect_to_docker_network"`
	CustomInternalName                     *string    `db:"custom_internal_name" json:"custom_internal_name"`
	IsContainerLabelEscapeEnabled          bool       `db:"is_container_label_escape_enabled" json:"is_container_label_escape_enabled"`
	IsEnvSortingEnabled                    bool       `db:"is_env_sorting_enabled" json:"is_env_sorting_enabled"`
	IsContainerLabelReadonlyEnabled        bool       `db:"is_container_label_readonly_enabled" json:"is_container_label_readonly_enabled"`
	IsPreserveRepositoryEnabled            bool       `db:"is_preserve_repository_enabled" json:"is_preserve_repository_enabled"`
	DisableBuildCache                      bool       `db:"disable_build_cache" json:"disable_build_cache"`
	IsSpa                                  bool       `db:"is_spa" json:"is_spa"`
	IsGitShallowCloneEnabled               bool       `db:"is_git_shallow_clone_enabled" json:"is_git_shallow_clone_enabled"`
	IsPrDeploymentsPublicEnabled           bool       `db:"is_pr_deployments_public_enabled" json:"is_pr_deployments_public_enabled"`
	UseBuildSecrets                        bool       `db:"use_build_secrets" json:"use_build_secrets"`
	StopGracePeriod                        *int64     `db:"stop_grace_period" json:"stop_grace_period"`
	InjectBuildArgsToDockerfile            bool       `db:"inject_build_args_to_dockerfile" json:"inject_build_args_to_dockerfile"`
	IncludeSourceCommitInBuild             bool       `db:"include_source_commit_in_build" json:"include_source_commit_in_build"`
	DockerImagesToKeep                     int64      `db:"docker_images_to_keep" json:"docker_images_to_keep"`
	CustomContainerNamePrefix              *string    `db:"custom_container_name_prefix" json:"custom_container_name_prefix"`
	RedactAllEnvValuesInLogs               bool       `db:"redact_all_env_values_in_logs" json:"redact_all_env_values_in_logs"`
	TraefikCertificateResolver             *string    `db:"traefik_certificate_resolver" json:"traefik_certificate_resolver"`
	IncludeCoolifyDefaultVariables         bool       `db:"include_coolify_default_variables" json:"include_coolify_default_variables"`
	IsPermanentRedirectEnabled             bool       `db:"is_permanent_redirect_enabled" json:"is_permanent_redirect_enabled"`
	RollingUpdateDrainSeconds              int64      `db:"rolling_update_drain_seconds" json:"rolling_update_drain_seconds"`
	UseProductionValuesInPreviews          bool       `db:"use_production_values_in_previews" json:"use_production_values_in_previews"`
	DismissedRecommendations               *JSON      `db:"dismissed_recommendations" json:"dismissed_recommendations"`
	IsImageScanEnabled                     bool       `db:"is_image_scan_enabled" json:"is_image_scan_enabled"`
	ImageBuildsByTeam                      *bool      `db:"image_builds_by_team" json:"image_builds_by_team"`
	IsAutoCancelQueuedDeploymentsEnabled   bool       `db:"is_auto_cancel_queued_deployments_enabled" json:"is_auto_cancel_queued_deployments_enabled"`
	IsAutoCancelBuildingDeploymentsEnabled bool       `db:"is_auto_cancel_building_deployments_enabled" json:"is_auto_cancel_building_deployments_enabled"`
	IncludeNetworkHostsInBuild             bool       `db:"include_network_hosts_in_build" json:"include_network_hosts_in_build"`
	HasUnlinkedConfigFile                  bool       `db:"has_unlinked_config_file" json:"has_unlinked_config_file"`
	IsPrDeploymentsPublicApprovalRequired  bool       `db:"is_pr_deployments_public_approval_required" json:"is_pr_deployments_public_approval_required"`
}

func (ApplicationSetting) TableName() string  { return "application_settings" }
func (ApplicationSetting) RecordKind() string { return "application_setting" }
