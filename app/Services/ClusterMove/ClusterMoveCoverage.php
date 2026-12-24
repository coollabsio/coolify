<?php

namespace App\Services\ClusterMove;

/**
 * The move decision for every column of a v4 application or database (decision 0041), like
 * ServerTransferCoverage. A column is mapped to the cluster resource, not moved because it has no
 * user value there (runtime state, an ID, or a setting that the cluster makes itself), or lost: the
 * user set something that the cluster resource does not have. The move dialog lists each lost
 * setting that has a value. ClusterMoveCoverageTest fails when a column has no decision.
 */
final class ClusterMoveCoverage
{
    public const MAPPED = 'Mapped to the cluster resource.';

    private const RUNTIME = 'Runtime state of the v4 resource.';

    private const NEW = 'The cluster resource gets its own value.';

    private const PROXY = 'v4 proxy setting; the ingress Nodes make their own routes.';

    private const DATA = 'The data volume is copied, so the database does not initialize again.';

    /** @var list<string> */
    public const ALWAYS = ['id', 'uuid', 'created_at', 'updated_at', 'deleted_at', 'config_hash', 'config_key', 'status', 'destination_type', 'destination_id', 'environment_id'];

    /**
     * Settings that the cluster resource does not have: the label in the dialog, and the value that
     * means "not set". A value that differs from it is listed as lost.
     *
     * @var array<string, array<string, array{0: string, 1: mixed}>>
     */
    public const LOST = [
        'applications' => [
            'static_image' => ['Static image', 'nginx:alpine'],
            'install_command' => ['Install command', null],
            'build_command' => ['Build command', null],
            'custom_docker_build_options' => ['Custom Docker build options', null],
            'ports_mappings' => ['Port mappings (use Published Ports)', null],
            'limits_memory_swap' => ['Memory swap limit', '0'],
            'limits_memory_swappiness' => ['Memory swappiness', 60],
            'limits_cpuset' => ['CPU set', null],
            'limits_cpu_shares' => ['CPU shares', 1024],
            'custom_nginx_configuration' => ['Custom Nginx configuration', null],
            'custom_network_aliases' => ['Network aliases', null],
            'max_restart_count' => ['Restart limit', 0],
            'swarm_replicas' => ['Swarm replicas', 1],
            'swarm_placement_constraints' => ['Swarm placement constraints', null],
            'replicas' => ['Replicas', 1],
            'load_balancer_strategy' => ['Load balancer strategy other than round robin (the cluster ingress balances round robin, with optional sticky sessions)', 'round_robin'],
            'git_ssh_known_hosts' => ['SSH known hosts', null],
            'docker_compose_custom_start_command' => ['Custom Docker Compose start command', null],
            'docker_compose_custom_build_command' => ['Custom Docker Compose build command', null],
        ],
        'application_settings' => [
            'is_spa' => ['Single page application mode', false],
            'is_log_drain_enabled' => ['Log drain', false],
            'disable_build_cache' => ['Disable build cache', false],
            'is_build_server_enabled' => ['Build server', false],
            'connect_to_docker_network' => ['Connect to the predefined network', false],
            'custom_internal_name' => ['Custom internal name', null],
            'is_consistent_container_name_enabled' => ['Consistent container name', false],
            'custom_container_name_prefix' => ['Container name prefix', null],
            'stop_grace_period' => ['Stop grace period', null],
            'is_image_scan_enabled' => ['Image scans', false],
            'is_pr_deployments_public_enabled' => ['Public pull request deployments', false],
            'is_raw_compose_deployment_enabled' => ['Raw Docker Compose deployment', false],
        ],
        'services' => [
            'connect_to_docker_network' => ['Connect to the predefined network', false],
            'is_maintenance_enabled' => ['Maintenance mode', false],
        ],
        'service_applications' => [
            'is_log_drain_enabled' => ['Log drain', false],
            'is_gzip_enabled' => ['Gzip compression turned off', true],
            'is_stripprefix_enabled' => ['Strip prefix turned off', true],
            'redirect' => ['Redirect between www and non-www', 'both'],
            'is_force_https_enabled' => ['Force HTTPS turned off', true],
            'is_permanent_redirect_enabled' => ['Permanent redirect', false],
            'max_restart_count' => ['Restart limit', 0],
            'traefik_certificate_resolver' => ['Traefik certificate resolver', null],
        ],
        'service_databases' => [
            'is_public' => ['Public port (use Published Ports)', false],
            'is_log_drain_enabled' => ['Log drain', false],
            'is_gzip_enabled' => ['Gzip compression turned off', true],
            'is_stripprefix_enabled' => ['Strip prefix turned off', true],
        ],
        'databases' => [
            'is_public' => ['Public port (use Published Ports)', false],
            'ports_mappings' => ['Port mappings (use Published Ports)', null],
            'limits_memory_swap' => ['Memory swap limit', '0'],
            'limits_memory_swappiness' => ['Memory swappiness', 60],
            'limits_cpuset' => ['CPU set', null],
            'limits_cpu_shares' => ['CPU shares', 1024],
            'is_log_drain_enabled' => ['Log drain', false],
            'custom_docker_run_options' => ['Custom Docker options (a cluster database has none, decision 0032)', null],
            'health_check_enabled' => ['Health check turned off (the cluster database uses the health check of its engine)', true],
        ],
    ];

    /**
     * The decision of each column of the `applications` table that LOST does not list.
     *
     * @var array<string, string>
     */
    public const APPLICATION = [
        'name' => self::MAPPED,
        'description' => self::MAPPED,
        'fqdn' => 'Mapped to the domains when the cluster resource is healthy, and kept for Move back.',
        'build_pack' => self::MAPPED,
        'git_repository' => self::MAPPED,
        'git_branch' => self::MAPPED,
        'git_commit_sha' => self::MAPPED,
        'source_type' => 'Mapped to the credential of the Git source.',
        'source_id' => 'Mapped to the credential of the Git source.',
        'private_key_id' => 'Mapped to the deploy key of the Git source.',
        'git_https_username' => 'Not moved: cluster builds read private repositories through a source or a deploy key.',
        'git_https_password' => 'Not moved: cluster builds read private repositories through a source or a deploy key.',
        'git_full_url' => 'Derived from the repository and the source.',
        'repository_project_id' => 'A cache of the GitHub repository ID; the cluster resource reads it again.',
        'base_directory' => self::MAPPED,
        'publish_directory' => self::MAPPED,
        'dockerfile' => self::MAPPED,
        'dockerfile_location' => self::MAPPED,
        'dockerfile_target_build' => 'Mapped to the build target.',
        'docker_registry_image_name' => self::MAPPED,
        'docker_registry_image_tag' => self::MAPPED,
        'start_command' => 'Mapped to the container command of a Docker image application.',
        'ports_exposes' => 'Mapped to the container port of each domain.',
        'health_check_enabled' => self::MAPPED,
        'health_check_type' => self::MAPPED,
        'health_check_command' => self::MAPPED,
        'health_check_path' => self::MAPPED,
        'health_check_port' => self::MAPPED,
        'health_check_host' => self::MAPPED,
        'health_check_method' => self::MAPPED,
        'health_check_return_code' => self::MAPPED,
        'health_check_scheme' => self::MAPPED,
        'health_check_response_text' => self::MAPPED,
        'health_check_interval' => self::MAPPED,
        'health_check_timeout' => self::MAPPED,
        'health_check_retries' => self::MAPPED,
        'health_check_start_period' => self::MAPPED,
        'custom_healthcheck_found' => self::MAPPED,
        'limits_memory' => 'Mapped to the memory limit.',
        'limits_memory_reservation' => 'Mapped to the memory reservation.',
        'limits_cpus' => 'Mapped to the CPU limit.',
        'custom_docker_run_options' => 'Mapped; the move checks it against the cluster rules (decision 0032).',
        'custom_labels' => 'Edited labels other than proxy and Coolify labels are mapped; the dialog lists edited labels as lost proxy labels.',
        'pre_deployment_command' => self::MAPPED,
        'pre_deployment_command_container' => 'A cluster application has one container.',
        'post_deployment_command' => self::MAPPED,
        'post_deployment_command_container' => 'A cluster application has one container.',
        'watch_paths' => self::MAPPED,
        'manual_webhook_secret_github' => self::MAPPED,
        'manual_webhook_secret_gitlab' => self::MAPPED,
        'manual_webhook_secret_bitbucket' => self::MAPPED,
        'manual_webhook_secret_gitea' => self::MAPPED,
        'preview_url_template' => self::MAPPED,
        'redirect' => 'Mapped to the www redirect.',
        'is_http_basic_auth_enabled' => self::MAPPED,
        'http_basic_auth_username' => self::MAPPED,
        'http_basic_auth_password' => 'Mapped; the cluster stores a bcrypt hash of it.',
        'http_basic_auth_hash_algorithm' => 'The cluster ingress uses bcrypt.',
        'http_basic_auth_bcrypt_cost' => 'The cluster ingress uses bcrypt with its own cost.',
        'http_basic_auth_argon2id_memory_cost' => 'The cluster ingress uses bcrypt.',
        'http_basic_auth_argon2id_time_cost' => 'The cluster ingress uses bcrypt.',
        'ip_allowlist' => 'Mapped to the IP allow list of the domains.',
        'noindex_domains' => 'Mapped to the noindex option of each domain.',
        'domain_port_overrides' => 'Mapped to the container port of each domain.',
        'docker_compose_location' => 'Mapped to the Compose location of the stack.',
        'docker_compose' => 'The stack parses the raw Compose file again.',
        'docker_compose_raw' => 'The stack reads the Compose file from Git again.',
        'docker_compose_domains' => 'Mapped to the domains of each stack service when the stack is healthy, and kept for Move back.',
        'docker_compose_image_overrides' => 'Lost: the dialog lists the active image overrides of security updates.',
        'compose_parsing_version' => 'v4 parser version; the stack has its own mapping version.',
        'is_maintenance_enabled' => 'Mapped to the maintenance mode of the cluster application (decision 0052).',
        'maintenance_page' => 'Mapped to the maintenance page; a page over 256 KiB is lost, and the dialog lists it.',
        'is_sticky_session_enabled' => 'Mapped to the sticky sessions of the load balancer (decision 0051).',
        'sticky_session_cookie_name' => 'Mapped to the sticky session cookie name.',
        'sticky_session_max_age' => 'Mapped to the sticky session max age.',
        'is_archive_source' => 'A static archive application has no Git source; the move refuses it.',
        'domain_dns_statuses' => 'The cluster resource checks its own DNS records.',
        'last_online_at' => self::RUNTIME,
        'restart_count' => self::RUNTIME,
        'last_restart_at' => self::RUNTIME,
        'last_restart_type' => self::RUNTIME,
        'restart_limit_reached' => self::RUNTIME,
        'container_present' => self::RUNTIME,
    ];

    /**
     * The decision of each column of the `application_settings` table that LOST does not list.
     *
     * @var array<string, string>
     */
    public const APPLICATION_SETTING = [
        'application_id' => self::NEW,
        'is_static' => 'Mapped to the Static build pack.',
        'is_git_submodules_enabled' => self::MAPPED,
        'is_git_lfs_enabled' => self::MAPPED,
        'is_git_shallow_clone_enabled' => self::MAPPED,
        'is_auto_deploy_enabled' => self::MAPPED,
        'is_auto_cancel_queued_deployments_enabled' => self::MAPPED,
        'is_auto_cancel_building_deployments_enabled' => self::MAPPED,
        'is_force_https_enabled' => self::MAPPED,
        'is_permanent_redirect_enabled' => self::MAPPED,
        'is_preview_deployments_enabled' => self::MAPPED,
        'use_production_values_in_previews' => self::MAPPED,
        'is_gzip_enabled' => self::MAPPED,
        'is_stripprefix_enabled' => self::MAPPED,
        'is_env_sorting_enabled' => self::MAPPED,
        'redact_all_env_values_in_logs' => self::MAPPED,
        'include_coolify_default_variables' => self::MAPPED,
        'is_gpu_enabled' => self::MAPPED,
        'gpu_count' => self::MAPPED,
        'gpu_device_ids' => self::MAPPED,
        'gpu_driver' => 'Cluster GPUs use the CDI devices of the Node (decision 0032).',
        'gpu_options' => 'Cluster GPUs use the CDI devices of the Node (decision 0032).',
        'is_debug_enabled' => 'v4 deployment log setting.',
        'is_include_timestamps' => 'v4 log view setting.',
        'is_swarm_only_worker_nodes' => 'Swarm setting.',
        'is_container_label_escape_enabled' => self::PROXY,
        'is_container_label_readonly_enabled' => self::PROXY,
        'is_preserve_repository_enabled' => 'v4 deployment setting; a cluster build never keeps the repository.',
        'use_build_secrets' => 'Cluster builds pass locked variables as build secrets (decision 0012).',
        'inject_build_args_to_dockerfile' => 'Cluster builds pass build variables as build arguments (decision 0012).',
        'include_source_commit_in_build' => 'v4 build setting.',
        'docker_images_to_keep' => 'Nodes keep their images with the cleanup of decision 0027.',
        'traefik_certificate_resolver' => self::PROXY,
        'rolling_update_drain_seconds' => 'Cluster deploys drain the old container themselves (decision 0022).',
        'image_builds_by_team' => 'v4 build setting.',
        'include_network_hosts_in_build' => 'v4 build setting.',
        'dismissed_recommendations' => 'v4 page state.',
        'has_unlinked_config_file' => 'v4 coolify.json state.',
        'is_pr_deployments_public_approval_required' => 'Only used with public pull request deployments.',
    ];

    /**
     * The decision of each column of a v4 service (it moves as a stack) that LOST does not list.
     *
     * @var array<string, string>
     */
    public const SERVICE = [
        'name' => 'Mapped to the stack name.',
        'description' => self::MAPPED,
        'server_id' => 'The stack runs on a server of the cluster.',
        'docker_compose_raw' => 'Mapped to the Compose file of the stack.',
        'docker_compose' => 'The stack parses the raw Compose file again.',
        'service_type' => 'Mapped to the template of the stack.',
        'is_container_label_escape_enabled' => self::PROXY,
        'compose_parsing_version' => 'v4 parser version; the stack has its own mapping version.',
        'redact_all_env_values_in_logs' => 'Cluster logs redact the values of locked variables.',
        'include_coolify_default_variables' => 'Each stack service gets the default variables of the cluster.',
        'maintenance_page' => 'Only used with maintenance mode.',
        'template_reference_hash' => 'v4 template update state.',
        'template_dismissed_hash' => 'v4 template update state.',
        'config_meta' => 'v4 coolify.json state.',
    ];

    /**
     * The decision of each column of a service application or service database that LOST does not list.
     *
     * @var array<string, string>
     */
    public const SERVICE_RESOURCE = [
        'name' => 'The Compose service name is the stack service.',
        'human_name' => 'v4 display name.',
        'description' => 'v4 display text.',
        'fqdn' => 'Mapped to the domains of the stack service when the stack is healthy, and kept for Move back.',
        'domain_port_overrides' => 'Mapped to the container port of each domain.',
        'noindex_domains' => 'Mapped to the noindex option of each domain.',
        'domain_endpoints' => 'v4 proxy endpoints; the ingress routes each domain itself.',
        'domain_dns_statuses' => 'The cluster resource checks its own DNS records.',
        'required_fqdn' => 'Template flag; the stack generates the domains that the Compose file needs.',
        'ports' => self::PROXY,
        'exposes' => self::PROXY,
        'image' => 'The stack takes the image from the Compose file.',
        'service_id' => self::NEW,
        'application_id' => 'v4 link of a Compose application database to its application.',
        'is_domain_removed' => 'v4 state that keeps a removed domain removed; the stack takes its domains from the current ones.',
        'is_include_timestamps' => 'v4 log view setting.',
        'last_online_at' => self::RUNTIME,
        'is_migrated' => 'v4 template migration state.',
        'is_removed_from_compose' => 'v4 state of a service that the Compose file no longer has.',
        'restart_count' => self::RUNTIME,
        'restart_limit_reached' => self::RUNTIME,
        'last_restart_at' => self::RUNTIME,
        'last_restart_type' => self::RUNTIME,
        'public_port' => 'Only used with a public port.',
        'public_port_timeout' => 'Only used with a public port.',
        'custom_type' => 'v4 database type of the backup page.',
        'exclude_from_status' => 'The stack status counts a finished one-time service as done.',
    ];

    /**
     * The decision of the columns that every standalone database table has, and that LOST does not list.
     *
     * @var array<string, string>
     */
    public const DATABASE = [
        'name' => self::MAPPED,
        'description' => self::MAPPED,
        'image' => 'Mapped. The same image reads the copied data.',
        'public_port' => 'Only used with a public port.',
        'public_port_timeout' => 'Only used with a public port.',
        'limits_memory' => 'Mapped to the memory limit.',
        'limits_memory_reservation' => 'Mapped to the memory reservation.',
        'limits_cpus' => 'Mapped to the CPU limit.',
        'enable_ssl' => self::MAPPED,
        'ssl_mode' => self::MAPPED,
        'health_check_interval' => self::MAPPED,
        'health_check_timeout' => self::MAPPED,
        'health_check_retries' => self::MAPPED,
        'health_check_start_period' => self::MAPPED,
        'redact_all_env_values_in_logs' => self::MAPPED,
        'include_coolify_default_variables' => self::MAPPED,
        'is_include_timestamps' => 'v4 log view setting.',
        'legacy_password_quoting' => 'v4 start command setting; cluster databases read the password from their environment.',
        'started_at' => self::RUNTIME,
        'last_online_at' => self::RUNTIME,
        'restart_count' => self::RUNTIME,
        'last_restart_at' => self::RUNTIME,
        'last_restart_type' => self::RUNTIME,
        // Engine credentials and configuration.
        'postgres_user' => 'Mapped to POSTGRES_USER.',
        'postgres_password' => 'Mapped to POSTGRES_PASSWORD.',
        'postgres_db' => 'Mapped to POSTGRES_DB.',
        'postgres_initdb_args' => self::DATA,
        'postgres_host_auth_method' => self::DATA,
        'postgres_conf' => 'Mapped to the custom configuration.',
        'init_scripts' => 'Mapped to the init scripts.',
        'mysql_root_password' => 'Mapped to MYSQL_ROOT_PASSWORD.',
        'mysql_user' => 'Mapped to MYSQL_USER.',
        'mysql_password' => 'Mapped to MYSQL_PASSWORD.',
        'mysql_database' => 'Mapped to MYSQL_DATABASE.',
        'mysql_conf' => 'Mapped to the custom configuration.',
        'mariadb_root_password' => 'Mapped to MARIADB_ROOT_PASSWORD.',
        'mariadb_user' => 'Mapped to MARIADB_USER.',
        'mariadb_password' => 'Mapped to MARIADB_PASSWORD.',
        'mariadb_database' => 'Mapped to MARIADB_DATABASE.',
        'mariadb_conf' => 'Mapped to the custom configuration.',
        'mongo_initdb_root_username' => 'Mapped to MONGO_INITDB_ROOT_USERNAME.',
        'mongo_initdb_root_password' => 'Mapped to MONGO_INITDB_ROOT_PASSWORD.',
        'mongo_initdb_database' => 'Mapped to MONGO_INITDB_DATABASE.',
        'mongo_conf' => 'Mapped to the custom configuration.',
        'redis_conf' => 'Mapped to the custom configuration.',
        'keydb_password' => 'Mapped to REDIS_PASSWORD.',
        'keydb_conf' => 'Mapped to the custom configuration.',
        'dragonfly_password' => 'Mapped to REDIS_PASSWORD.',
        'clickhouse_admin_user' => 'Mapped to CLICKHOUSE_USER.',
        'clickhouse_admin_password' => 'Mapped to CLICKHOUSE_PASSWORD.',
        'clickhouse_db' => 'Mapped to CLICKHOUSE_DB.',
    ];

    /**
     * The decision of a column, or null when it has none.
     */
    public static function decision(string $table, string $column): ?string
    {
        if (in_array($column, self::ALWAYS, true)) {
            return self::NEW;
        }
        $lostGroup = str_starts_with($table, 'standalone_') ? 'databases' : $table;
        if (isset(self::LOST[$lostGroup][$column])) {
            return 'Lost: '.self::LOST[$lostGroup][$column][0];
        }

        return match (true) {
            $table === 'applications' => self::APPLICATION[$column] ?? null,
            $table === 'application_settings' => self::APPLICATION_SETTING[$column] ?? null,
            $table === 'services' => self::SERVICE[$column] ?? null,
            $table === 'service_applications', $table === 'service_databases' => self::SERVICE_RESOURCE[$column] ?? null,
            str_starts_with($table, 'standalone_') => self::DATABASE[$column] ?? null,
            default => null,
        };
    }

    /**
     * The labels of the lost settings that have a value on the resource or its settings row.
     *
     * @param  array<string, mixed>  $attributes  The raw attributes of the row.
     * @return list<string>
     */
    public static function lostSettings(string $table, array $attributes): array
    {
        $lostGroup = str_starts_with($table, 'standalone_') ? 'databases' : $table;
        $lost = [];
        foreach (self::LOST[$lostGroup] ?? [] as $column => [$label, $unset]) {
            if (! array_key_exists($column, $attributes)) {
                continue;
            }
            $value = $attributes[$column];
            if ($value === null || $value === '') {
                continue;
            }
            if (is_bool($unset) ? filter_var($value, FILTER_VALIDATE_BOOLEAN) === $unset : (string) $value === (string) $unset) {
                continue;
            }
            $lost[] = $label;
        }

        return $lost;
    }
}
