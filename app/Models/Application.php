<?php

namespace App\Models;

use App\Enums\ApplicationDeploymentStatus;
use App\Enums\BuildPackTypes;
use App\Enums\HttpBasicAuthHashAlgorithm;
use App\Enums\LoadBalancerStrategy;
use App\Enums\ProxyTypes;
use App\Exceptions\DeploymentException;
use App\Rules\ValidIpAllowlist;
use App\Services\Access\AccessResolver;
use App\Services\Access\BuildServerAccess;
use App\Services\ApplicationLoadBalancer;
use App\Services\ComposeIncludeFlattener;
use App\Services\ConfigurationGenerator;
use App\Services\DeploymentConfiguration\ApplicationConfigurationSnapshot;
use App\Services\DeploymentConfiguration\ConfigurationDiff;
use App\Services\DeploymentConfiguration\ConfigurationDiffer;
use App\Services\ImageScan\ResourceScans;
use App\Services\ProjectConfig\ManagedResources;
use App\Support\DomainPortOverrides;
use App\Support\DomainUrlParts;
use App\Support\StaticSiteArchive;
use App\Support\ValidationPatterns;
use App\Traits\Auditable;
use App\Traits\ClearsGlobalSearchCache;
use App\Traits\HasComposeVolumeWarnings;
use App\Traits\HasConfiguration;
use App\Traits\HasImageScans;
use App\Traits\HasMaintenancePage;
use App\Traits\HasMetrics;
use App\Traits\HasNoindexDomains;
use App\Traits\HasResourceLinks;
use App\Traits\HasSafeStringAttribute;
use App\Traits\HasSecretManager;
use App\Traits\HasStars;
use App\Traits\ReleasesManagedDnsRecords;
use App\Traits\ScopedByAccessGrants;
use Database\Factories\ApplicationFactory;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Casts\Attribute;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Database\Eloquent\SoftDeletes;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use OpenApi\Attributes as OA;
use RuntimeException;
use Spatie\Activitylog\Models\Activity;
use Spatie\Url\Url;
use Symfony\Component\Yaml\Yaml;

#[OA\Schema(
    description: 'Application model',
    type: 'object',
    properties: [
        'id' => ['type' => 'integer', 'description' => 'The application identifier in the database.'],
        'description' => ['type' => 'string', 'nullable' => true, 'description' => 'The application description.'],
        'repository_project_id' => ['type' => 'integer', 'nullable' => true, 'description' => 'The repository project identifier.'],
        'uuid' => ['type' => 'string', 'description' => 'The application UUID.'],
        'name' => ['type' => 'string', 'description' => 'The application name.'],
        'fqdn' => ['type' => 'string', 'nullable' => true, 'description' => 'The application domains.'],
        'noindex_domains' => ['type' => 'array', 'items' => ['type' => 'string'], 'nullable' => true, 'description' => 'The subset of the application domains served with an X-Robots-Tag: noindex, nofollow response header.'],
        'config_hash' => ['type' => 'string', 'description' => 'Configuration hash.'],
        'git_repository' => ['type' => 'string', 'description' => 'Git repository URL.'],
        'git_branch' => ['type' => 'string', 'description' => 'Git branch.'],
        'git_commit_sha' => ['type' => 'string', 'description' => 'Git commit SHA.'],
        'git_full_url' => ['type' => 'string', 'nullable' => true, 'description' => 'Git full URL.'],
        'git_ssh_known_hosts' => ['type' => 'string', 'nullable' => true, 'description' => 'SSH host keys (known_hosts lines) of self-hosted Git hosts that git over SSH accepts. Saved on the first deployment.'],
        'git_https_username' => ['type' => 'string', 'nullable' => true, 'description' => 'Username for HTTPS access to a private repository on a custom Git host. The password or token is never returned.'],
        'docker_registry_image_name' => ['type' => 'string', 'nullable' => true, 'description' => 'Docker registry image name.'],
        'docker_registry_image_tag' => ['type' => 'string', 'nullable' => true, 'description' => 'Docker registry image tag.'],
        'build_pack' => ['type' => 'string', 'description' => 'Build pack.', 'enum' => ['nixpacks', 'railpack', 'static', 'dockerfile', 'dockercompose']],
        'static_image' => ['type' => 'string', 'description' => 'Static image used when static site is deployed.'],
        'install_command' => ['type' => 'string', 'description' => 'Install command.'],
        'build_command' => ['type' => 'string', 'description' => 'Build command.'],
        'start_command' => ['type' => 'string', 'description' => 'Start command.'],
        'ports_exposes' => ['type' => 'string', 'description' => 'Ports exposes.'],
        'ports_mappings' => ['type' => 'string', 'nullable' => true, 'description' => 'Ports mappings.'],
        'custom_network_aliases' => ['type' => 'string', 'nullable' => true, 'description' => 'Network aliases for Docker container.'],
        'base_directory' => ['type' => 'string', 'description' => 'Base directory for all commands.'],
        'publish_directory' => ['type' => 'string', 'description' => 'Publish directory.'],
        'health_check_enabled' => ['type' => 'boolean', 'description' => 'Health check enabled.'],
        'health_check_path' => ['type' => 'string', 'description' => 'Health check path.'],
        'health_check_port' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check port.'],
        'health_check_host' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check host.'],
        'health_check_method' => ['type' => 'string', 'description' => 'Health check method.'],
        'health_check_return_code' => ['type' => 'integer', 'description' => 'Health check return code.'],
        'health_check_scheme' => ['type' => 'string', 'description' => 'Health check scheme.'],
        'health_check_response_text' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check response text.'],
        'health_check_interval' => ['type' => 'integer', 'description' => 'Health check interval in seconds.'],
        'health_check_timeout' => ['type' => 'integer', 'description' => 'Health check timeout in seconds.'],
        'health_check_retries' => ['type' => 'integer', 'description' => 'Health check retries count.'],
        'health_check_start_period' => ['type' => 'integer', 'description' => 'Health check start period in seconds.'],
        'health_check_type' => ['type' => 'string', 'description' => 'Health check type: http or cmd.', 'enum' => ['http', 'cmd']],
        'health_check_command' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check command for CMD type.'],
        'limits_memory' => ['type' => 'string', 'description' => 'Memory limit.'],
        'limits_memory_swap' => ['type' => 'string', 'description' => 'Memory swap limit.'],
        'limits_memory_swappiness' => ['type' => 'integer', 'description' => 'Memory swappiness.'],
        'limits_memory_reservation' => ['type' => 'string', 'description' => 'Memory reservation.'],
        'limits_cpus' => ['type' => 'string', 'description' => 'CPU limit.'],
        'limits_cpuset' => ['type' => 'string', 'nullable' => true, 'description' => 'CPU set.'],
        'limits_cpu_shares' => ['type' => 'integer', 'description' => 'CPU shares.'],
        'status' => ['type' => 'string', 'description' => 'Application status.'],
        'preview_url_template' => ['type' => 'string',  'description' => 'Preview URL template.'],
        'max_restart_count' => ['type' => 'integer', 'description' => 'Maximum container restart count before stopping.'],
        'destination_type' => ['type' => 'string', 'description' => 'Destination type.'],
        'destination_id' => ['type' => 'integer', 'description' => 'Destination identifier.'],
        'source_id' => ['type' => 'integer', 'nullable' => true, 'description' => 'Source identifier.'],
        'private_key_id' => ['type' => 'integer', 'nullable' => true, 'description' => 'Private key identifier.'],
        'environment_id' => ['type' => 'integer', 'description' => 'Environment identifier.'],
        'dockerfile' => ['type' => 'string', 'nullable' => true, 'description' => 'Dockerfile content. Used for dockerfile build pack.'],
        'is_archive_source' => ['type' => 'boolean', 'description' => 'The static site is deployed from uploaded archives instead of a Git repository.'],
        'dockerfile_location' => ['type' => 'string', 'description' => 'Dockerfile location.'],
        'custom_labels' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom labels.'],
        'dockerfile_target_build' => ['type' => 'string', 'nullable' => true, 'description' => 'Dockerfile target build.'],
        'manual_webhook_secret_github' => ['type' => 'string', 'nullable' => true, 'description' => 'Manual webhook secret for GitHub.'],
        'manual_webhook_secret_gitlab' => ['type' => 'string', 'nullable' => true, 'description' => 'Manual webhook secret for GitLab.'],
        'manual_webhook_secret_bitbucket' => ['type' => 'string', 'nullable' => true, 'description' => 'Manual webhook secret for Bitbucket.'],
        'manual_webhook_secret_gitea' => ['type' => 'string', 'nullable' => true, 'description' => 'Manual webhook secret for Gitea.'],
        'docker_compose_location' => ['type' => 'string', 'description' => 'Docker compose location.'],
        'docker_compose' => ['type' => 'string', 'nullable' => true, 'description' => 'Docker compose content. Used for docker compose build pack.'],
        'docker_compose_raw' => ['type' => 'string', 'nullable' => true, 'description' => 'Docker compose raw content.'],
        'docker_compose_domains' => ['type' => 'string', 'nullable' => true, 'description' => 'Docker compose domains.'],
        'docker_compose_custom_start_command' => ['type' => 'string', 'nullable' => true, 'description' => 'Docker compose custom start command.'],
        'docker_compose_custom_build_command' => ['type' => 'string', 'nullable' => true, 'description' => 'Docker compose custom build command.'],
        'replicas' => ['type' => 'integer', 'description' => 'Number of containers on one server. Not used by the dockercompose build pack.'],
        'load_balancer_strategy' => ['type' => 'string', 'enum' => ['round_robin', 'least_connections', 'least_time', 'client_ip'], 'description' => 'How the proxy picks a replica for a request.'],
        'is_sticky_session_enabled' => ['type' => 'boolean', 'description' => 'Keep a visitor on one replica with a cookie.'],
        'sticky_session_cookie_name' => ['type' => 'string', 'description' => 'Name of the sticky session cookie. Lowercase letters, digits, - and _, starting with a letter.'],
        'sticky_session_max_age' => ['type' => 'integer', 'nullable' => true, 'description' => 'Seconds that the sticky session cookie lasts. Null lasts until the browser closes.'],
        'swarm_replicas' => ['type' => 'integer', 'nullable' => true, 'description' => 'Swarm replicas. Only used for swarm deployments.'],
        'swarm_placement_constraints' => ['type' => 'string', 'nullable' => true, 'description' => 'Swarm placement constraints. Only used for swarm deployments.'],
        'custom_docker_run_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom docker run options.'],
        'custom_docker_build_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom docker build options, for example --cache-from and --cache-to. Supports the {{COOLIFY_BRANCH}}, {{COOLIFY_RESOURCE_UUID}}, and {{SOURCE_COMMIT}} placeholders.'],
        'post_deployment_command' => ['type' => 'string', 'nullable' => true, 'description' => 'Post deployment command.'],
        'post_deployment_command_container' => ['type' => 'string', 'nullable' => true, 'description' => 'Post deployment command container.'],
        'pre_deployment_command' => ['type' => 'string', 'nullable' => true, 'description' => 'Pre deployment command.'],
        'pre_deployment_command_container' => ['type' => 'string', 'nullable' => true, 'description' => 'Pre deployment command container.'],
        'watch_paths' => ['type' => 'string', 'nullable' => true, 'description' => 'Watch paths.'],
        'custom_healthcheck_found' => ['type' => 'boolean', 'description' => 'Custom healthcheck found.'],
        'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'How to set redirect with Traefik / Caddy. www<->non-www.', 'enum' => ['www', 'non-www', 'both']],
        'created_at' => ['type' => 'string', 'format' => 'date-time', 'description' => 'The date and time when the application was created.'],
        'updated_at' => ['type' => 'string', 'format' => 'date-time', 'description' => 'The date and time when the application was last updated.'],
        'deleted_at' => ['type' => 'string', 'format' => 'date-time', 'nullable' => true, 'description' => 'The date and time when the application was deleted.'],
        'compose_parsing_version' => ['type' => 'string', 'description' => 'How Coolify parse the compose file.'],
        'custom_nginx_configuration' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom Nginx configuration base64 encoded.'],
        'is_http_basic_auth_enabled' => ['type' => 'boolean', 'description' => 'HTTP Basic Authentication enabled.'],
        'http_basic_auth_username' => ['type' => 'string', 'nullable' => true, 'description' => 'Username for HTTP Basic Authentication'],
        'http_basic_auth_password' => ['type' => 'string', 'nullable' => true, 'description' => 'Password for HTTP Basic Authentication'],
        'http_basic_auth_hash_algorithm' => ['type' => 'string', 'enum' => ['bcrypt', 'argon2id'], 'description' => 'Hash algorithm for the HTTP Basic Authentication password. Argon2id needs the Caddy proxy, version 2.11 or newer.'],
        'http_basic_auth_bcrypt_cost' => ['type' => 'integer', 'minimum' => 4, 'maximum' => 14, 'description' => 'Bcrypt cost for the HTTP Basic Authentication password.'],
        'http_basic_auth_argon2id_memory_cost' => ['type' => 'integer', 'minimum' => 8192, 'maximum' => 262144, 'description' => 'Argon2id memory cost in KiB for the HTTP Basic Authentication password.'],
        'http_basic_auth_argon2id_time_cost' => ['type' => 'integer', 'minimum' => 1, 'maximum' => 12, 'description' => 'Argon2id time cost (iterations) for the HTTP Basic Authentication password.'],
        'ip_allowlist' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated IP addresses or CIDR ranges allowed to reach the application through the proxy. Empty allows everyone.'],
        new OA\Property(property: 'settings', ref: '#/components/schemas/ApplicationSetting'),
    ]
)]

class Application extends BaseModel
{
    /**
     * The history list never loads logs or configuration payloads.
     */
    public const DEPLOYMENT_HISTORY_COLUMNS = [
        'id',
        'application_id',
        'deployment_uuid',
        'pull_request_id',
        'status',
        'commit',
        'commit_message',
        'is_webhook',
        'is_api',
        'is_mcp',
        'rollback',
        'server_id',
        'server_name',
        'created_at',
        'updated_at',
        'finished_at',
    ];

    public const MAX_REPLICAS = 20;

    public const STICKY_SESSION_COOKIE_NAME_PATTERN = '/^[a-z][a-z0-9_-]{0,63}$/';

    public const MIN_STICKY_SESSION_MAX_AGE = 60;

    public const MAX_STICKY_SESSION_MAX_AGE = 365 * 24 * 60 * 60;

    /** @use HasFactory<ApplicationFactory> */
    use Auditable, ClearsGlobalSearchCache, HasComposeVolumeWarnings, HasConfiguration, HasFactory, HasImageScans, HasMaintenancePage, HasMetrics, HasNoindexDomains, HasResourceLinks, HasSafeStringAttribute, HasSecretManager, HasStars, ReleasesManagedDnsRecords, ScopedByAccessGrants, SoftDeletes;

    public const MAX_DOCKER_COMPOSE_SIZE_BYTES = 5 * 1024 * 1024;

    public const MAX_DOCKER_COMPOSE_COLLECTION_ALIASES = 256;

    /**
     * Configuration pages that do not apply to a site deployed from uploaded archives, as route name prefixes.
     */
    private const ARCHIVE_SITE_HIDDEN_ROUTES = [
        'project.application.environment-variables',
        'project.application.persistent-storage',
        'project.application.backup.',
        'project.application.scheduled-tasks',
        'project.application.webhooks',
    ];

    private static $parserVersion = '5';

    /**
     * Set by a preview deployment that uses the Compose file of its pull request (not saved). The parser then
     * reads the variables and file storages of the application, but does not add or change them.
     */
    public bool $usesPullRequestComposeFile = false;

    protected $attributes = [
        'max_restart_count' => 0,
    ];

    protected $fillable = [
        'name',
        'description',
        'fqdn',
        'noindex_domains',
        'domain_port_overrides',
        'git_repository',
        'git_branch',
        'git_commit_sha',
        'git_full_url',
        'git_ssh_known_hosts',
        'git_https_username',
        'git_https_password',
        'docker_registry_image_name',
        'docker_registry_image_tag',
        'build_pack',
        'static_image',
        'install_command',
        'build_command',
        'start_command',
        'ports_exposes',
        'ports_mappings',
        'base_directory',
        'publish_directory',
        'health_check_enabled',
        'health_check_path',
        'health_check_port',
        'health_check_host',
        'health_check_method',
        'health_check_return_code',
        'health_check_scheme',
        'health_check_response_text',
        'health_check_interval',
        'health_check_timeout',
        'health_check_retries',
        'health_check_start_period',
        'health_check_type',
        'health_check_command',
        'limits_memory',
        'limits_memory_swap',
        'limits_memory_swappiness',
        'limits_memory_reservation',
        'limits_cpus',
        'limits_cpuset',
        'limits_cpu_shares',
        'status',
        'preview_url_template',
        'dockerfile',
        'dockerfile_location',
        'dockerfile_target_build',
        'custom_labels',
        'custom_docker_run_options',
        'custom_docker_build_options',
        'post_deployment_command',
        'post_deployment_command_container',
        'pre_deployment_command',
        'pre_deployment_command_container',
        'manual_webhook_secret_github',
        'manual_webhook_secret_gitlab',
        'manual_webhook_secret_bitbucket',
        'manual_webhook_secret_gitea',
        'docker_compose_location',
        'docker_compose',
        'docker_compose_raw',
        'docker_compose_domains',
        'docker_compose_image_overrides',
        'domain_dns_statuses',
        'docker_compose_custom_start_command',
        'docker_compose_custom_build_command',
        'replicas',
        'load_balancer_strategy',
        'is_sticky_session_enabled',
        'sticky_session_cookie_name',
        'sticky_session_max_age',
        'swarm_replicas',
        'swarm_placement_constraints',
        'watch_paths',
        'redirect',
        'compose_parsing_version',
        'custom_nginx_configuration',
        'is_archive_source',
        'custom_network_aliases',
        'custom_healthcheck_found',
        'nixpkgsarchive',
        'is_http_basic_auth_enabled',
        'http_basic_auth_username',
        'http_basic_auth_password',
        'http_basic_auth_hash_algorithm',
        'http_basic_auth_bcrypt_cost',
        'http_basic_auth_argon2id_memory_cost',
        'http_basic_auth_argon2id_time_cost',
        'ip_allowlist',
        'connect_to_docker_network',
        'force_domain_override',
        'is_container_label_escape_enabled',
        'use_build_server',
        'config_hash',
        'last_online_at',
        'restart_count',
        'max_restart_count',
        'restart_limit_reached',
        'container_present',
        'last_restart_at',
        'last_restart_type',
        'uuid',
        'environment_id',
        'destination_id',
        'destination_type',
        'source_id',
        'source_type',
        'repository_project_id',
        'private_key_id',
    ];

    protected $appends = ['server_status'];

    /**
     * Free-form commands and configuration that can embed credentials. Only users who can
     * update the application and `read:sensitive` tokens may read them.
     */
    public const COMMAND_AND_CONFIGURATION_ATTRIBUTES = [
        'install_command',
        'build_command',
        'start_command',
        'pre_deployment_command',
        'post_deployment_command',
        'health_check_command',
        'health_check_response_text',
        'custom_docker_run_options',
        'custom_docker_build_options',
        'docker_compose_custom_start_command',
        'docker_compose_custom_build_command',
        'custom_nginx_configuration',
    ];

    /**
     * Credentials that the API accepts but never returns, also not to `read:sensitive` or `root` tokens.
     */
    public const WRITE_ONLY_ATTRIBUTES = [
        'git_https_password',
    ];

    /**
     * Sensitive fields hidden by default in serialized output (toArray/toJson).
     * API controllers should call makeVisible([...]) for callers with the
     * `read:sensitive` or `root` token ability. Internal serializers (deployment
     * job, compose generation) must makeVisible explicitly before toArray().
     */
    protected $hidden = [
        ...self::COMMAND_AND_CONFIGURATION_ATTRIBUTES,
        ...self::WRITE_ONLY_ATTRIBUTES,
        'http_basic_auth_password',
        'manual_webhook_secret_github',
        'manual_webhook_secret_gitlab',
        'manual_webhook_secret_bitbucket',
        'manual_webhook_secret_gitea',
        'dockerfile',
        'docker_compose',
        'docker_compose_raw',
        'custom_labels',
        'domain_dns_statuses',
        'domain_port_overrides',
    ];

    /**
     * The repository URL can hold credentials (`https://user:token@host/repo`). Serialized output keeps them only
     * where the caller can read the other secrets of the application, which makes the hidden attributes visible.
     */
    public function attributesToArray()
    {
        $attributes = parent::attributesToArray();
        if (in_array('build_command', $this->getHidden(), true)) {
            foreach (['git_repository', 'git_full_url'] as $key) {
                if (array_key_exists($key, $attributes)) {
                    $attributes[$key] = gitUrlWithoutCredentials($attributes[$key]);
                }
            }
        }

        return $attributes;
    }

    protected function casts(): array
    {
        return [
            'is_http_basic_auth_enabled' => 'boolean',
            'http_basic_auth_password' => 'encrypted',
            'git_https_password' => 'encrypted',
            'http_basic_auth_hash_algorithm' => HttpBasicAuthHashAlgorithm::class,
            'manual_webhook_secret_github' => 'encrypted',
            'manual_webhook_secret_gitlab' => 'encrypted',
            'manual_webhook_secret_bitbucket' => 'encrypted',
            'manual_webhook_secret_gitea' => 'encrypted',
            'noindex_domains' => 'array',
            'domain_dns_statuses' => 'array',
            'domain_port_overrides' => 'array',
            'docker_compose_image_overrides' => 'array',
            'replicas' => 'integer',
            'load_balancer_strategy' => LoadBalancerStrategy::class,
            'is_sticky_session_enabled' => 'boolean',
            'sticky_session_max_age' => 'integer',
            'restart_count' => 'integer',
            'max_restart_count' => 'integer',
            'restart_limit_reached' => 'boolean',
            'container_present' => 'boolean',
            'last_restart_at' => 'datetime',
            'is_maintenance_enabled' => 'boolean',
            'health_check_enabled' => 'boolean',
            'custom_healthcheck_found' => 'boolean',
            'is_archive_source' => 'boolean',
        ];
    }

    protected static function booted()
    {
        static::creating(function ($application) {
            $application->manual_webhook_secret_github ??= Str::random(40);
            $application->manual_webhook_secret_gitlab ??= Str::random(40);
            $application->manual_webhook_secret_bitbucket ??= Str::random(40);
            $application->manual_webhook_secret_gitea ??= Str::random(40);
            $application->compose_parsing_version = self::$parserVersion;
        });
        static::addGlobalScope('withRelations', function ($builder) {
            $builder->withCount([
                'additional_servers',
                'additional_networks',
            ]);
        });
        static::saving(function ($application) {
            if (! $application->exists || $application->isDirty(BuildServerAccess::APPLICATION_FIELDS)) {
                BuildServerAccess::authorizeChange($application);
            }
            if ($application->isDirty('docker_compose_raw')) {
                EnvironmentVariable::authorizeAddedSharedVariableReferencesInCompose($application, $application->getOriginal('docker_compose_raw'), $application->docker_compose_raw);
            }
            // The generated compose holds the shared variable values of the old scope, which the display redaction no longer knows.
            if ($application->exists && $application->isDirty(['environment_id', 'destination_id', 'destination_type']) && ! $application->isDirty('docker_compose')) {
                $application->docker_compose = null;
            }
            $payload = [];
            if ($application->isDirty('fqdn')) {
                if ($application->fqdn === '') {
                    $application->fqdn = null;
                }
                if ($application->build_pack !== BuildPackTypes::DOCKERCOMPOSE->value || filled($application->fqdn)) {
                    $normalized = DomainPortOverrides::normalize($application->fqdn, $application->domain_port_overrides);
                    $application->fqdn = $normalized['fqdn'];
                    $application->domain_port_overrides = $normalized['overrides'];
                }
                $payload['fqdn'] = $application->fqdn;
                $application->syncNoindexDomains();
            }
            if ($application->isDirty('install_command')) {
                $payload['install_command'] = str($application->install_command)->trim();
            }
            if ($application->isDirty('build_command')) {
                $payload['build_command'] = str($application->build_command)->trim();
            }
            if ($application->isDirty('start_command')) {
                $payload['start_command'] = str($application->start_command)->trim();
            }
            if ($application->isDirty('base_directory')) {
                $payload['base_directory'] = str($application->base_directory)->trim();
            }
            if ($application->isDirty('publish_directory')) {
                $payload['publish_directory'] = str($application->publish_directory)->trim();
            }
            if ($application->isDirty('git_repository')) {
                $payload['git_repository'] = str($application->git_repository)->trim();
            }
            if ($application->isDirty('git_branch')) {
                $payload['git_branch'] = str($application->git_branch)->trim();
            }
            if ($application->isDirty('git_commit_sha')) {
                $payload['git_commit_sha'] = str($application->git_commit_sha)->trim();
            }
            if ($application->isDirty('status')) {
                $payload['last_online_at'] = now();
            }
            if ($application->isDirty('custom_nginx_configuration')) {
                if ($application->custom_nginx_configuration === '') {
                    $payload['custom_nginx_configuration'] = null;
                }
            }
            if (count($payload) > 0) {
                $application->fill($payload);
            }

            // Buildpack switching cleanup logic
            if ($application->isDirty('build_pack')) {
                $originalBuildPack = $application->getOriginal('build_pack');

                // Clear Docker Compose specific data when switching away from dockercompose
                if ($originalBuildPack === 'dockercompose') {
                    $application->docker_compose_domains = null;
                    $application->docker_compose_raw = null;
                    // The generated compose holds resolved secrets and is not used by other build packs.
                    $application->docker_compose = null;

                    // Remove SERVICE_FQDN_* and SERVICE_URL_* environment variables
                    $application->environment_variables()
                        ->where(function ($q) {
                            $q->where('key', 'LIKE', 'SERVICE_FQDN_%')
                                ->orWhere('key', 'LIKE', 'SERVICE_URL_%');
                        })
                        ->delete();
                    $application->environment_variables_preview()
                        ->where(function ($q) {
                            $q->where('key', 'LIKE', 'SERVICE_FQDN_%')
                                ->orWhere('key', 'LIKE', 'SERVICE_URL_%');
                        })
                        ->delete();
                }

                // Clear Dockerfile specific data when switching away from dockerfile
                if ($originalBuildPack === 'dockerfile') {
                    $application->dockerfile = null;
                    $application->dockerfile_location = null;
                    $application->dockerfile_target_build = null;
                    $application->custom_healthcheck_found = false;
                }
            }
        });
        static::updated(function (Application $application) {
            // A preview knows that the branch of its pull request is in the repository only for the repository that it
            // was recorded for (ApplicationPreview::recordSameRepository()). The next webhook records it again.
            if ($application->wasChanged(['git_repository', 'source_id', 'source_type'])) {
                $application->previews()->update(['is_same_repository' => false]);
            }
        });
        static::created(function ($application) {
            // New applications keep build-time values out of image layers. Clones and server transfer
            // imports overwrite this row with the settings of their source application.
            ApplicationSetting::create([
                'application_id' => $application->id,
                'use_build_secrets' => true,
            ]);
            // A check before the save can have read the settings that did not exist yet. A clone keeps those of its source.
            if ($application->relationLoaded('settings') && $application->getRelation('settings') === null) {
                $application->unsetRelation('settings');
            }

            // Add default NIXPACKS_NODE_VERSION environment variable for Nixpacks applications
            if ($application->build_pack === 'nixpacks') {
                EnvironmentVariable::create([
                    'key' => 'NIXPACKS_NODE_VERSION',
                    'value' => '22',
                    'is_multiline' => false,
                    'is_literal' => false,
                    'is_buildtime' => true,
                    'is_runtime' => false,
                    'is_preview' => false,
                    'resourceable_type' => Application::class,
                    'resourceable_id' => $application->id,
                ]);
            }
        });
        static::forceDeleting(function ($application) {
            $application->update(['fqdn' => null]);
            Storage::deleteDirectory(StaticSiteArchive::storageDirectory($application));
            $application->settings()->delete();
            $application->persistentStorages()->delete();
            $application->environment_variables()->delete();
            $application->environment_variables_preview()->delete();
            $application->secretManagerLinks()->delete();
            foreach ($application->scheduled_tasks as $task) {
                $task->delete();
            }
            $application->tags()->detach();
            $application->previews()->delete();
            foreach ($application->deployment_queue as $deployment) {
                $deployment->delete();
            }
        });
    }

    public function customNetworkAliases(): Attribute
    {
        return Attribute::make(
            set: function ($value) {
                if (is_null($value) || $value === '') {
                    return null;
                }

                if (is_string($value)) {
                    // A plain alias such as "2024" can also be a valid JSON number.
                    $decoded = json_decode($value, true);
                    if (is_array($decoded) || is_string($decoded)) {
                        $value = $decoded;
                    }
                }

                if (is_string($value)) {
                    $value = explode(',', $value);
                }

                $value = collect($value)
                    ->map(function ($alias) {
                        if (is_string($alias)) {
                            return str_replace(' ', '-', trim($alias));
                        }

                        return null;
                    })
                    ->filter(fn ($alias) => $alias !== null && $alias !== '')
                    ->uniqueStrict()
                    ->values()
                    ->toArray();

                return empty($value) ? null : json_encode($value);
            },
            get: function ($value) {
                if (is_null($value)) {
                    return null;
                }

                if (is_string($value) && $this->isJson($value)) {
                    $decoded = json_decode($value, true);

                    // Return as comma-separated string, not array
                    return is_array($decoded) ? implode(',', $decoded) : $value;
                }

                return $value;
            }
        );
    }

    /**
     * Get custom_network_aliases as an array
     */
    public function customNetworkAliasesArray(): Attribute
    {
        return Attribute::make(
            get: function () {
                $value = $this->getRawOriginal('custom_network_aliases');
                if (is_null($value)) {
                    return null;
                }

                if (is_string($value) && $this->isJson($value)) {
                    return json_decode($value, true);
                }

                return is_array($value) ? $value : [];
            }
        );
    }

    /**
     * Check if a string is a valid JSON
     */
    private function isJson($string)
    {
        if (! is_string($string)) {
            return false;
        }
        json_decode($string);

        return json_last_error() === JSON_ERROR_NONE;
    }

    public static function ownedByCurrentTeamAPI(int $teamId)
    {
        return Application::whereRelation('environment.project.team', 'id', $teamId)->orderBy('name');
    }

    /**
     * Filter the applications of a team (API and MCP listings).
     * A project, environment, or server UUID that the team does not own matches no application.
     * Status and name are case-insensitive substring matches. Status matches the aggregated status of multi-server applications.
     *
     * @param  array{tag?: ?string, project_uuid?: ?string, environment_uuid?: ?string, server_uuid?: ?string, status?: ?string, name?: ?string}  $filters
     */
    public function scopeApplyListFilters(Builder $query, int $teamId, array $filters): Builder
    {
        $tag = $filters['tag'] ?? null;
        $projectUuid = $filters['project_uuid'] ?? null;
        $environmentUuid = $filters['environment_uuid'] ?? null;
        $serverUuid = $filters['server_uuid'] ?? null;
        $status = $filters['status'] ?? null;
        $name = $filters['name'] ?? null;

        return $query
            ->when($tag !== null, fn (Builder $query) => $query->whereHas('tags', fn (Builder $q) => $q->where('name', $tag)))
            ->when($projectUuid !== null, function (Builder $query) use ($projectUuid, $teamId) {
                $project = Project::where('team_id', $teamId)->where('uuid', $projectUuid)->first();
                if (! $project) {
                    $query->whereRaw('1 = 0');

                    return;
                }
                $query->whereHas('environment', fn (Builder $q) => $q->where('project_id', $project->id));
            })
            ->when($environmentUuid !== null, function (Builder $query) use ($environmentUuid, $teamId) {
                $environment = Environment::ownedByCurrentTeamAPI($teamId)->where('uuid', $environmentUuid)->first();
                if (! $environment) {
                    $query->whereRaw('1 = 0');

                    return;
                }
                $query->where('environment_id', $environment->id);
            })
            ->when($serverUuid !== null, function (Builder $query) use ($serverUuid, $teamId) {
                $server = Server::whereTeamId($teamId)->where('uuid', $serverUuid)->first();
                if (! $server) {
                    $query->whereRaw('1 = 0');

                    return;
                }
                $standaloneDockerIds = $server->standaloneDockers()->pluck('id');
                $swarmDockerIds = $server->swarmDockers()->pluck('id');
                $query->where(function (Builder $q) use ($standaloneDockerIds, $swarmDockerIds, $server) {
                    $q->where(fn (Builder $inner) => $inner->where('destination_type', StandaloneDocker::class)->whereIn('destination_id', $standaloneDockerIds))
                        ->orWhere(fn (Builder $inner) => $inner->where('destination_type', SwarmDocker::class)->whereIn('destination_id', $swarmDockerIds))
                        ->orWhereHas('additional_servers', fn (Builder $inner) => $inner->where('servers.id', $server->id));
                });
            })
            ->when($name !== null, fn (Builder $query) => apiWhereContains($query, 'name', $name))
            ->when($status !== null, fn (Builder $query) => $query->whereStatusContains($status));
    }

    /**
     * Match the status that the application returns: the stored status for one server,
     * and the status aggregated with the additional servers (for example `degraded:unhealthy`) for more servers.
     */
    public function scopeWhereStatusContains(Builder $query, string $status): Builder
    {
        $needle = mb_strtolower($status);
        $multiServerIds = (clone $query)
            ->setEagerLoads([])
            ->with('additional_servers')
            ->has('additional_servers')
            ->get(['applications.id', 'applications.status'])
            ->filter(fn (Application $application) => str_contains(mb_strtolower($application->status), $needle))
            ->modelKeys();

        return $query->where(fn (Builder $q) => $q
            ->where(fn (Builder $single) => apiWhereContains($single->doesntHave('additional_servers'), 'status', $status))
            ->orWhereIn('id', $multiServerIds));
    }

    /**
     * Get query builder for applications owned by current team.
     * If you need all applications without further query chaining, use ownedByCurrentTeamCached() instead.
     */
    public static function ownedByCurrentTeam()
    {
        return Application::whereRelation('environment.project.team', 'id', currentTeam()->id)->orderBy('name');
    }

    /**
     * Get all applications owned by current team (cached for request duration).
     */
    public static function ownedByCurrentTeamCached()
    {
        return once(function () {
            return Application::ownedByCurrentTeam()->get();
        });
    }

    public function getContainersToStop(Server $server, bool $previewDeployments = false): array
    {
        $containers = $previewDeployments
            ? getCurrentApplicationContainerStatus($server, $this, includePullrequests: true)
            : getCurrentApplicationContainerStatus($server, $this, 0);

        return $containers->pluck('Names')->toArray();
    }

    /**
     * Removes the folders of the application and its previews on the server, by default the main server.
     */
    public function deleteConfigurations(?Server $server = null)
    {
        $server ??= data_get($this, 'destination.server');
        $workdir = $this->workdir();
        // A uuid such as ".." would point the folder at its parent.
        if (preg_match('/\A[a-zA-Z0-9_-]+\z/', (string) $this->uuid) === 1) {
            $workdirs = $this->previews()->withTrashed()->pluck('pull_request_id')
                ->map(fn (int $pullRequestId): string => $this->deploymentWorkdir($pullRequestId))
                ->prepend($workdir)
                ->map(fn (string $path): string => escapeshellarg($path))
                ->implode(' ');
            instant_remote_process(["rm -rf {$workdirs}"], $server, false);
        }
    }

    /**
     * Removes the volumes by the names that Coolify stored, on the server, by default the main server.
     */
    public function deleteVolumes(?Server $server = null)
    {
        $persistentStorages = $this->persistentStorages()->get();
        if ($persistentStorages->isEmpty()) {
            return;
        }
        $server ??= data_get($this, 'destination.server');
        foreach ($persistentStorages as $storage) {
            if ($storage->is_external || $storage->isSharedWithAnotherResource()) {
                continue;
            }
            instant_remote_process(['docker volume rm -f '.escapeshellarg($storage->name)], $server, false);
        }
    }

    /**
     * Removes the network of the application on the server, by default the main server.
     */
    public function deleteConnectedNetworks(?Server $server = null)
    {
        $uuid = $this->uuid;
        $server ??= data_get($this, 'destination.server');
        instant_remote_process(["docker network disconnect {$uuid} coolify-proxy"], $server, false);
        instant_remote_process(["docker network rm {$uuid}"], $server, false);
    }

    /**
     * Domains of the application, or of every service of a Docker Compose application.
     *
     * @return Collection<int, array{url: string, force_https: bool}>
     */
    public function maintenanceDomains(): Collection
    {
        if ($this->build_pack === 'dockercompose') {
            $urls = collect(json_decode($this->docker_compose_domains ?: '[]', true) ?: [])
                ->flatMap(fn ($service) => explode(',', (string) data_get($service, 'domain', '')));
        } else {
            $urls = collect($this->fqdns);
        }
        $forceHttps = (bool) $this->isForceHttpsEnabled();

        return $urls->map(fn ($url) => trim((string) $url))
            ->filter()
            ->map(fn (string $url) => ['url' => $url, 'force_https' => $forceHttps])
            ->values();
    }

    /**
     * The custom container labels, when the user edits them. Docker Compose applications
     * take their labels from the compose file, so their domain routes apply.
     *
     * @return Collection<int, string>|null
     */
    public function maintenanceProxyLabels(): ?Collection
    {
        if ($this->build_pack === 'dockercompose' || $this->settings?->is_container_label_readonly_enabled !== false || blank($this->custom_labels)) {
            return null;
        }
        $labels = decodeBase64EncodedLabels($this->custom_labels) ?? $this->custom_labels;

        return collect(preg_split("/\r\n|\n|\r/", $labels));
    }

    /**
     * The URLs that the proxy routes to the application: the hosts of manually managed labels,
     * or else the stored domains.
     *
     * @return array<int, string>
     */
    public function publicUrls(): array
    {
        return $this->proxyLabelUrls() ?? str($this->fqdn)->explode(',')->map(fn (string $url) => trim($url))->filter()->values()->all();
    }

    /**
     * The URLs that the custom container labels route (Traefik `Host(...)` rules and Caddy site
     * addresses), when the user edits the labels. Null when the labels come from the domains, or when
     * no host can be read from them (for example `Host(`${DOMAIN}`)`), so the stored domains apply.
     *
     * @return array<int, string>|null
     */
    public function proxyLabelUrls(): ?array
    {
        $labels = $this->maintenanceProxyLabels();
        if ($labels === null) {
            return null;
        }

        $hosts = [];
        foreach ($this->maintenanceTraefikRoutersFromLabels($labels) as $router) {
            preg_match_all('/(?<![A-Za-z])Host\(([^)]*)\)/i', $router['rule'], $hostArguments);
            foreach ($hostArguments[1] as $arguments) {
                preg_match_all('/[`"\']([^`"\']+)[`"\']/', $arguments, $matches);
                foreach ($matches[1] as $host) {
                    $hosts[strtolower(trim($host))][] = $router['tls'] !== null ? 'https' : 'http';
                }
            }
        }
        foreach ($this->maintenanceCaddySitesFromLabels($labels) as $site) {
            foreach (preg_split('/[\s,]+/', $site['address'], -1, PREG_SPLIT_NO_EMPTY) as $address) {
                $isHttp = str_starts_with($address, 'http://') || str_ends_with($address, ':80');
                $host = parse_url(preg_match('#^https?://#', $address) ? $address : "https://{$address}", PHP_URL_HOST);
                if (is_string($host)) {
                    $hosts[strtolower($host)][] = $isHttp ? 'http' : 'https';
                }
            }
        }

        $urls = collect($hosts)
            ->filter(fn (array $schemes, string $host) => preg_match('/^[a-z0-9*][a-z0-9.*-]*$/', $host) === 1)
            ->map(fn (array $schemes, string $host) => (in_array('https', $schemes, true) ? 'https' : 'http')."://{$host}")
            ->values()
            ->all();

        return $urls === [] ? null : $urls;
    }

    /**
     * The custom container labels that a preview container also gets. Proxy labels are left out,
     * because they route the domains of the main application. Previews get their own proxy labels.
     *
     * @return Collection<int, string>
     */
    public function previewCustomLabels(): Collection
    {
        if (blank($this->custom_labels)) {
            return collect();
        }
        $labels = decodeBase64EncodedLabels($this->custom_labels) ?? $this->custom_labels;

        return collect(preg_split("/\r\n|\n|\r/", $labels))
            ->map(fn (string $label) => trim($label))
            ->filter(function (string $label) {
                $key = str($label)->before('=')->trim()->value();

                return $key !== '' && ! self::isReservedContainerLabelKey($key);
            })
            ->values();
    }

    /**
     * Whether the proxy (Traefik, Caddy) or Coolify reads a container label with this key. A preview gets these
     * labels only from Coolify: not from the custom labels of the application, and not from an image that an
     * untrusted pull request built.
     */
    public static function isReservedContainerLabelKey(string $key): bool
    {
        $key = str($key)->trim()->lower()->value();

        return str_starts_with($key, 'traefik.')
            || str_starts_with($key, 'caddy')
            || str_starts_with($key, 'coolify.');
    }

    /**
     * @return Collection<int, Server>
     */
    public function maintenanceServers(): Collection
    {
        return collect([$this->destination?->server])
            ->concat($this->additional_servers)
            ->filter()
            ->unique('id')
            ->values();
    }

    public function additional_servers()
    {
        return $this->belongsToMany(Server::class, 'additional_destinations')
            ->withPivot('standalone_docker_id', 'status');
    }

    public function additional_networks()
    {
        return $this->belongsToMany(StandaloneDocker::class, 'additional_destinations')
            ->withPivot('server_id', 'status');
    }

    /**
     * The reason why this application cannot get a persistent volume, or null if it can.
     */
    public function persistentStorageUnavailableReason(): ?string
    {
        if ($this->additional_servers()->exists()) {
            return 'Applications that use multiple servers cannot have persistent storage because volumes are not shared between servers.';
        }

        return null;
    }

    public function runsReplicas(): bool
    {
        return $this->replicas > 1 && $this->replicasUnavailableReason() === null;
    }

    public function statusContainerName(): string
    {
        return $this->runsReplicas() ? "Replicas ({$this->replicas})" : 'Container';
    }

    /**
     * A Docker Compose application cannot deploy before its Compose file is loaded. Nobody can load the Compose
     * file of an application that coolify.json manages, so its deployment loads it.
     */
    public function needsComposeFile(): bool
    {
        return $this->build_pack === 'dockercompose'
            && is_null($this->docker_compose_raw)
            && ! ManagedResources::isManaged($this);
    }

    public function loadBalancer(): ApplicationLoadBalancer
    {
        return new ApplicationLoadBalancer($this);
    }

    /**
     * The reason why this application cannot run more than one replica, or null if it can.
     */
    public function replicasUnavailableReason(): ?string
    {
        if ($this->build_pack === 'dockercompose') {
            return 'Set deploy.replicas for a service in the Compose file.';
        }
        if ($this->destination?->server?->isSwarm()) {
            return 'Set the replicas of a Swarm server on the Swarm page.';
        }
        if ($this->additional_servers()->exists()) {
            return 'Replicas run on one server. Remove the additional servers to use replicas.';
        }
        if (count($this->ports_mappings_array) > 0) {
            return 'Only one container can publish a host port. Remove the port mappings to use replicas.';
        }
        if ($this->settings?->is_consistent_container_name_enabled) {
            return 'Replicas cannot share one container name. Turn off the consistent container name to use replicas.';
        }
        if (str($this->custom_docker_run_options)->contains('--ip')) {
            return 'Replicas cannot share one IP address. Remove the custom IP address to use replicas.';
        }

        return null;
    }

    /**
     * The reason why this application cannot deploy to additional servers, or null if it can.
     * When a server is given, also check that the server can route the application like the primary server.
     */
    public function additionalServersUnavailableReason(?Server $server = null): ?string
    {
        if ($this->destination_type === SwarmDocker::class) {
            return 'Applications on Docker Swarm cannot use multiple servers.';
        }
        if ($this->build_pack === 'dockercompose') {
            return 'Docker Compose applications cannot use multiple servers.';
        }
        if ($this->persistentStorages()->exists()) {
            return 'Applications with persistent storage cannot use multiple servers because volumes are not shared between servers.';
        }
        if ($this->replicas > 1) {
            return 'Replicas run on one server. Set the replicas to 1 to use multiple servers.';
        }
        if ($server) {
            return $this->proxyMismatchReason($server);
        }

        return null;
    }

    /**
     * The reason why the server cannot route this application, or null if it can.
     * Proxy labels are generated for the primary server, so Traefik labels do not work on a Caddy server and the reverse.
     */
    public function proxyMismatchReason(Server $server): ?string
    {
        $routingProxies = [ProxyTypes::TRAEFIK->value, ProxyTypes::CADDY->value];
        $primaryProxy = $this->destination?->server?->proxyType();
        $serverProxy = $server->proxyType();
        if (! in_array($primaryProxy, $routingProxies, true) || ! in_array($serverProxy, $routingProxies, true) || $primaryProxy === $serverProxy) {
            return null;
        }

        return "The primary server uses {$primaryProxy} and {$server->name} uses {$serverProxy}. All servers of an application must use the same proxy, because they share the same proxy labels.";
    }

    public function is_public_repository(): bool
    {
        if (data_get($this, 'source.is_public')) {
            return true;
        }

        return false;
    }

    /**
     * Watch paths filter Git webhook deployments. Deploy-key applications have no
     * source but receive manual webhooks, so a source is not required.
     */
    public function supportsWatchPaths(): bool
    {
        return $this->git_based() && ! $this->is_public_repository();
    }

    public function isGithubAppSource(): bool
    {
        return $this->source instanceof GithubApp;
    }

    /** A raw Compose deployment and an old Compose parser version do not get the proxy labels of these settings. */
    public function supportsProxyAccessSettings(?string $buildPack = null, ?bool $isRawComposeDeployment = null): bool
    {
        return ($buildPack ?? $this->build_pack) !== 'dockercompose'
            || ((int) $this->compose_parsing_version >= 3 && ! ($isRawComposeDeployment ?? $this->settings?->is_raw_compose_deployment_enabled));
    }

    /**
     * The field and the message of the first access setting that an application without proxy labels cannot use.
     *
     * @return array<string, string>
     */
    public static function unsupportedProxyAccessErrors(bool $isHttpBasicAuthEnabled, ?string $ipAllowlist): array
    {
        $reason = ' cannot be used for a raw Docker Compose deployment or an application with an old Compose parser version, because Coolify does not add its proxy labels there. Add the labels to the Compose file.';

        return match (true) {
            $isHttpBasicAuthEnabled => ['is_http_basic_auth_enabled' => 'HTTP basic authentication'.$reason],
            filled($ipAllowlist) => ['ip_allowlist' => 'The IP allowlist'.$reason],
            default => [],
        };
    }

    public function usesArgon2idBasicAuth(): bool
    {
        return $this->http_basic_auth_hash_algorithm === HttpBasicAuthHashAlgorithm::ARGON2ID
            && $this->destination->server->caddySupportsArgon2idBasicAuth();
    }

    public function isForceHttpsEnabled()
    {
        return data_get($this, 'settings.is_force_https_enabled', false);
    }

    public function isPermanentRedirectEnabled(): bool
    {
        return (bool) data_get($this, 'settings.is_permanent_redirect_enabled', false);
    }

    public function isStripprefixEnabled()
    {
        return data_get($this, 'settings.is_stripprefix_enabled', true);
    }

    public function isGzipEnabled()
    {
        return data_get($this, 'settings.is_gzip_enabled', true);
    }

    public function link()
    {
        if (data_get($this, 'environment.project.uuid')) {
            return route('project.application.configuration', [
                'project_uuid' => data_get($this, 'environment.project.uuid'),
                'environment_uuid' => data_get($this, 'environment.uuid'),
                'application_uuid' => data_get($this, 'uuid'),
            ]);
        }

        return null;
    }

    public function stoppedAfterRestartLimit(): bool
    {
        return str($this->status)->startsWith('exited')
            && $this->container_present === true
            && $this->restart_limit_reached === true;
    }

    public function settings()
    {
        return $this->hasOne(ApplicationSetting::class);
    }

    /**
     * Whether logs hide every environment value, or only locked values.
     */
    public function redactsAllEnvValuesInLogs(): bool
    {
        return $this->settings?->redact_all_env_values_in_logs ?? true;
    }

    public function persistentStorages()
    {
        return $this->morphMany(LocalPersistentVolume::class, 'resource')->orderBy('id');
    }

    public function fileStorages()
    {
        return $this->morphMany(LocalFileVolume::class, 'resource')->orderBy('id');
    }

    public function type()
    {
        return 'application';
    }

    public function publishDirectory(): Attribute
    {
        return Attribute::make(
            set: fn ($value) => $value ? '/'.ltrim($value, '/') : null,
        );
    }

    public function gitBranchLocation(): Attribute
    {
        return Attribute::make(
            get: function () {
                if (! $this->git_based()) {
                    return null;
                }
                $base_dir = $this->base_directory ?? '/';
                if (! is_null($this->source?->html_url) && ! is_null($this->git_repository) && ! is_null($this->git_branch)) {
                    if ($this->source instanceof GiteaApp) {
                        return "{$this->sourceRepositoryUrl()}/src/branch/{$this->git_branch}{$base_dir}";
                    }
                    if (str($this->git_repository)->contains('bitbucket')) {
                        return "{$this->sourceRepositoryUrl()}/src/{$this->git_branch}{$base_dir}";
                    }

                    return "{$this->sourceRepositoryUrl()}/tree/{$this->git_branch}{$base_dir}";
                }
                $httpsRepository = $this->httpsUrlFromSshGitRepository();
                if (is_string($httpsRepository)) {
                    if (str($this->git_repository)->contains('bitbucket')) {
                        return "{$httpsRepository}/src/{$this->git_branch}{$base_dir}";
                    }

                    return "{$httpsRepository}/tree/{$this->git_branch}{$base_dir}";
                }

                return $this->httpGitRepositoryUrl();
            }
        );
    }

    public function gitWebhook(): Attribute
    {
        return Attribute::make(
            get: function () {
                if (! $this->git_based()) {
                    return null;
                }
                if (! is_null($this->source?->html_url) && ! is_null($this->git_repository) && ! is_null($this->git_branch)) {
                    return "{$this->sourceRepositoryUrl()}/settings/hooks";
                }
                $httpsRepository = $this->httpsUrlFromSshGitRepository();
                if (is_string($httpsRepository)) {
                    return "{$httpsRepository}/settings/hooks";
                }

                return $this->httpGitRepositoryUrl();
            }
        );
    }

    public function gitCommits(): Attribute
    {
        return Attribute::make(
            get: function () {
                if (! $this->git_based()) {
                    return null;
                }
                if (! is_null($this->source?->html_url) && ! is_null($this->git_repository) && ! is_null($this->git_branch)) {
                    if ($this->source instanceof GiteaApp) {
                        return "{$this->sourceRepositoryUrl()}/commits/branch/{$this->git_branch}";
                    }

                    return "{$this->sourceRepositoryUrl()}/commits/{$this->git_branch}";
                }
                $httpsRepository = $this->httpsUrlFromSshGitRepository();
                if (is_string($httpsRepository)) {
                    return "{$httpsRepository}/commits/{$this->git_branch}";
                }

                return $this->httpGitRepositoryUrl();
            }
        );
    }

    /**
     * The raw repository value is shown as a link, so only an http(s) URL is returned.
     */
    private function httpGitRepositoryUrl(): ?string
    {
        $repository = gitUrlWithoutCredentials($this->git_repository);
        if (! is_string($repository) || ! in_array(parse_url($repository, PHP_URL_SCHEME), ['http', 'https'], true)) {
            return null;
        }

        return $repository;
    }

    /**
     * Web URL of a commit. Null for a value that is not a commit SHA, for example `HEAD` (a deployment that
     * did not resolve the branch head) or the image tag of a Docker image application.
     */
    public function gitCommitLink(?string $link): ?string
    {
        if (! $this->git_based()) {
            return null;
        }

        if (preg_match('/^[0-9a-f]{4,64}$/i', (string) $link) !== 1) {
            return null;
        }
        if (! is_null(data_get($this, 'source.html_url')) && ! is_null(data_get($this, 'git_repository')) && ! is_null(data_get($this, 'git_branch'))) {
            if (str($this->source->html_url)->contains('bitbucket')) {
                return "{$this->sourceRepositoryUrl()}/commits/{$link}";
            }

            return "{$this->sourceRepositoryUrl()}/commit/{$link}";
        }

        $git_repository = $this->git_repository;
        $httpsRepository = sshGitUrlToHttps($git_repository);
        if (is_string($httpsRepository)) {
            $git_repository = $httpsRepository;
        }

        if (! filter_var($git_repository, FILTER_VALIDATE_URL) || ! in_array(parse_url($git_repository, PHP_URL_SCHEME), ['http', 'https'], true)) {
            return null;
        }

        $url = Url::fromString(Str::replaceEnd('.git', '', $git_repository));
        $url = $url->withUserInfo('');
        $commitPath = str($git_repository)->contains('bitbucket') ? 'commits' : 'commit';
        $url = $url->withPath(Str::finish($url->getPath(), '/').$commitPath.'/'.$link);

        return $url->__toString();
    }

    /**
     * Web URL of the repository for an application with a Git source.
     * The repository is usually stored as owner/name, but deploy key and public applications can store a full SSH or http(s) URL.
     */
    private function sourceRepositoryUrl(): string
    {
        $httpsRepository = $this->httpsUrlFromSshGitRepository();
        if (is_string($httpsRepository)) {
            return $httpsRepository;
        }

        if (in_array(parse_url($this->git_repository, PHP_URL_SCHEME), ['http', 'https'], true)) {
            return (string) Url::fromString(Str::replaceEnd('.git', '', $this->git_repository))->withUserInfo('');
        }

        return "{$this->source->html_url}/{$this->git_repository}";
    }

    private function httpsUrlFromSshGitRepository(): ?string
    {
        $httpsRepository = sshGitUrlToHttps($this->git_repository);

        if (! is_string($httpsRepository)) {
            return null;
        }

        return Str::replaceEnd('.git', '', $httpsRepository);
    }

    public function dockerfileLocation(): Attribute
    {
        return Attribute::make(
            set: function ($value) {
                if (is_null($value) || $value === '') {
                    return $this->build_pack === 'dockerfile' ? '/Dockerfile' : null;
                }

                if ($value !== '/') {
                    return Str::start(Str::replaceEnd('/', '', $value), '/');
                }

                return Str::start($value, '/');
            }
        );
    }

    public function dockerComposeLocation(): Attribute
    {
        return Attribute::make(
            set: function ($value) {
                if (is_null($value) || $value === '') {
                    return '/docker-compose.yaml';
                } else {
                    if ($value !== '/') {
                        return Str::start(Str::replaceEnd('/', '', $value), '/');
                    }

                    return Str::start($value, '/');
                }
            }
        );
    }

    public function baseDirectory(): Attribute
    {
        return Attribute::make(
            set: fn ($value) => '/'.ltrim($value, '/'),
        );
    }

    public function portsMappings(): Attribute
    {
        return Attribute::make(
            set: fn ($value) => $value === '' ? null : $value,
        );
    }

    public function portsMappingsArray(): Attribute
    {
        return Attribute::make(
            get: fn () => is_null($this->ports_mappings)
                ? []
                : explode(',', $this->ports_mappings),

        );
    }

    public function isRunning()
    {
        return (bool) str($this->status)->startsWith('running');
    }

    public function isExited()
    {
        return (bool) str($this->status)->startsWith('exited');
    }

    public function realStatus()
    {
        return $this->getRawOriginal('status');
    }

    /**
     * Stores the allowlist as comma-separated unique entries, or null when empty.
     */
    protected function ipAllowlist(): Attribute
    {
        return Attribute::make(
            set: fn (?string $value) => implode(',', ValidIpAllowlist::entries($value)) ?: null,
        );
    }

    protected function serverStatus(): Attribute
    {
        return Attribute::make(
            get: function () {
                // Check main server infrastructure health
                $main_server_functional = $this->destination?->server?->isFunctional() ?? false;

                if (! $main_server_functional) {
                    return false;
                }

                // Check additional servers infrastructure health (not container status!)
                if ($this->relationLoaded('additional_servers') && $this->additional_servers->count() > 0) {
                    foreach ($this->additional_servers as $server) {
                        if (! $server->isFunctional()) {
                            return false;  // Real server infrastructure problem
                        }
                    }
                }

                return true;
            }
        );
    }

    public function status(): Attribute
    {
        return Attribute::make(
            set: function ($value) {
                if ($this->additional_servers->count() === 0) {
                    if (str($value)->contains('(')) {
                        $status = str($value)->before('(')->trim()->value();
                        $health = str($value)->after('(')->before(')')->trim()->value() ?? 'unhealthy';
                    } elseif (str($value)->contains(':')) {
                        $status = str($value)->before(':')->trim()->value();
                        $health = str($value)->after(':')->trim()->value() ?? 'unhealthy';
                    } else {
                        $status = $value;
                        $health = 'unhealthy';
                    }

                    return "$status:$health";
                } else {
                    if (str($value)->contains('(')) {
                        $status = str($value)->before('(')->trim()->value();
                        $health = str($value)->after('(')->before(')')->trim()->value() ?? 'unhealthy';
                    } elseif (str($value)->contains(':')) {
                        $status = str($value)->before(':')->trim()->value();
                        $health = str($value)->after(':')->trim()->value() ?? 'unhealthy';
                    } else {
                        $status = $value;
                        $health = 'unhealthy';
                    }

                    return "$status:$health";
                }
            },
            get: function ($value) {
                if ($this->additional_servers->count() === 0) {
                    // running (healthy)
                    if (str($value)->contains('(')) {
                        $status = str($value)->before('(')->trim()->value();
                        $health = str($value)->after('(')->before(')')->trim()->value() ?? 'unhealthy';
                    } elseif (str($value)->contains(':')) {
                        $status = str($value)->before(':')->trim()->value();
                        $health = str($value)->after(':')->trim()->value() ?? 'unhealthy';
                    } else {
                        $status = $value;
                        $health = 'unhealthy';
                    }

                    return "$status:$health";
                } else {
                    $complex_status = null;
                    $complex_health = null;
                    $complex_status = $main_server_status = str($value)->before(':')->value();
                    $complex_health = $main_server_health = str($value)->after(':')->value() ?? 'unhealthy';
                    $additional_servers_status = $this->additional_servers->pluck('pivot.status');
                    foreach ($additional_servers_status as $status) {
                        $server_status = str($status)->before(':')->value();
                        $server_health = str($status)->contains(':') ? str($status)->after(':')->value() : null;
                        if ($main_server_status !== $server_status) {
                            $complex_status = 'degraded';
                        }
                        if ($server_health !== null && $main_server_health !== $server_health) {
                            $complex_health = 'unhealthy';
                        }
                    }

                    return "$complex_status:$complex_health";
                }
            },
        );
    }

    public function customNginxConfiguration(): Attribute
    {
        return Attribute::make(
            set: fn ($value) => is_null($value) ? null : base64_encode($value),
            get: fn ($value) => is_null($value) ? null : base64_decode($value),
        );
    }

    public function portsExposesArray(): Attribute
    {
        return Attribute::make(
            get: fn () => is_null($this->ports_exposes)
                ? []
                : explode(',', $this->ports_exposes)
        );
    }

    public function tags()
    {
        return $this->morphToMany(Tag::class, 'taggable');
    }

    public function project()
    {
        return data_get($this, 'environment.project');
    }

    public function team()
    {
        return data_get($this, 'environment.project.team');
    }

    /**
     * The database containers in the Compose file of a Docker Compose application. They can have backup schedules.
     */
    public function databases(): HasMany
    {
        return $this->hasMany(ServiceDatabase::class);
    }

    /**
     * A deployments-only server cannot build this application, so a build server must build it.
     * Docker image applications build nothing, and Compose applications do not use build servers.
     */
    public function mustBuildOnBuildServer(Server $server): bool
    {
        return ! $server->canBuildApplications() && $this->supportsBuildServer();
    }

    /**
     * Docker image applications build nothing, and Compose applications do not support build servers.
     */
    public function supportsBuildServer(): bool
    {
        return ! in_array($this->build_pack, ['dockerimage', 'dockercompose'], true);
    }

    /**
     * The build server setting stays saved when the build pack changes, so it only counts for build packs that support it.
     */
    public function isBuildServerEnabled(): bool
    {
        return $this->supportsBuildServer() && (bool) data_get($this, 'settings.is_build_server_enabled');
    }

    /**
     * The build servers that can build a deployment of this application on $server. It is empty when
     * the deployment builds on $server, or when $server is an additional server that pulls the image.
     * Without $onlyUsable, it also has the build servers that are not reachable now.
     *
     * @return Collection<int, Server>
     */
    public function buildServerCandidates(Server $server, bool $onlyUsable = true): Collection
    {
        $pullsImage = str($this->docker_registry_image_name)->isNotEmpty()
            && $this->additional_servers()->wherePivot('server_id', $server->id)->exists();

        return $pullsImage ? collect() : $this->buildServersFor($server, $onlyUsable);
    }

    /**
     * The build servers that can build this application when $server builds nothing itself, see buildServerCandidates().
     *
     * @return Collection<int, Server>
     */
    public function buildServersFor(Server $server, bool $onlyUsable = true): Collection
    {
        if (! $this->mustBuildOnBuildServer($server) && ! $this->isBuildServerEnabled()) {
            return collect();
        }
        $teamId = $this->team()?->id;
        if ($teamId === null) {
            return collect();
        }

        return Server::buildServers($teamId, $onlyUsable)->whereKeyNot($server->id)->get();
    }

    /**
     * Another application of the team that builds and pushes an image with the same Docker image name.
     * Both push the same tags (the commit SHA, `latest`, `pr-<id>-<commit>`), so one application can run the image of the other.
     * The Docker image tag does not keep them apart: it is pushed in addition, and rollbacks read the commit SHA tag.
     * It checks every application of the team, also the ones that the actor cannot see, and compares the repositories
     * that the names resolve to (`acme/shop` and `docker.io/acme/shop` are the same).
     */
    public function otherApplicationBuildingSameImage(): ?Application
    {
        $buildPacksWithoutPushedImage = ['dockerimage', 'dockercompose'];
        $teamId = $this->team()?->id;
        if (blank($this->docker_registry_image_name) || in_array($this->build_pack, $buildPacksWithoutPushedImage, true) || $teamId === null) {
            return null;
        }
        $repository = self::registryRepository($this->docker_registry_image_name);

        return app(AccessResolver::class)->withoutVisibilityScope(fn () => Application::query()
            ->whereRelation('environment.project', 'team_id', $teamId)
            ->when($this->exists, fn ($query) => $query->whereKeyNot($this->id))
            ->whereNotNull('docker_registry_image_name')
            ->whereNotIn('build_pack', $buildPacksWithoutPushedImage)
            ->get()
            ->first(fn (Application $application) => self::registryRepository($application->docker_registry_image_name) === $repository));
    }

    /**
     * The repository that an image name resolves to: Docker Hub names get the `docker.io` registry and the
     * `library/` namespace. Names are compared without case.
     */
    public static function registryRepository(string $imageName): string
    {
        $name = strtolower(trim($imageName));
        $firstPart = str($name)->before('/')->value();
        $hasRegistry = str_contains($name, '/') && (str_contains($firstPart, '.') || str_contains($firstPart, ':') || $firstPart === 'localhost');
        $registry = $hasRegistry ? $firstPart : 'docker.io';
        $path = $hasRegistry ? str($name)->after('/')->value() : $name;
        if (in_array($registry, ['index.docker.io', 'registry-1.docker.io', 'registry.hub.docker.com'], true)) {
            $registry = 'docker.io';
        }
        if ($registry === 'docker.io' && ! str_contains($path, '/')) {
            $path = "library/{$path}";
        }

        return "{$registry}/{$path}";
    }

    /**
     * A resource of the team that runs the same Docker image name, and that $user cannot change.
     * A build pushes the image with the registry login of the server that builds it, so a user who sets this name
     * could replace the image that the other resource pulls: Docker image applications and Docker Compose applications
     * on deploy, standalone databases on start, and the applications and databases of services on a restart.
     */
    public function resourceUsingSameImageOutsideAccess(User $user): ?Model
    {
        return $this->resourcesUsingSameImage()->first(fn (Model $resource) => ! self::canUpdateImageResource($user, $resource));
    }

    /**
     * A member of the team who can change this application, but not another resource that runs the same Docker image.
     * A deployment has no actor (webhooks), so it refuses the push when such a member exists: the member could have set
     * the image name before the other resource used it.
     */
    public function memberWhoCanReplaceImageOutsideAccess(): ?User
    {
        $resources = $this->resourcesUsingSameImage();
        if ($resources->isEmpty()) {
            return null;
        }

        return $this->team()->members->first(fn (User $member) => $member->can('update', $this)
            && $resources->contains(fn (Model $resource) => ! self::canUpdateImageResource($member, $resource)));
    }

    /**
     * The other resources of the team that run the Docker image that this application pushes.
     * It reads every resource of the team, also those outside the access grants of the current user.
     *
     * @return Collection<int, Model>
     */
    public function resourcesUsingSameImage(): Collection
    {
        $buildPacksWithoutPushedImage = ['dockerimage', 'dockercompose'];
        $teamId = $this->team()?->id;
        if (blank($this->docker_registry_image_name) || in_array($this->build_pack, $buildPacksWithoutPushedImage, true) || $teamId === null) {
            return collect();
        }
        $repository = self::registryRepository($this->docker_registry_image_name);
        $usesRepository = fn (?string $image): bool => filled($image) && self::imageRepository($image) === $repository;

        return app(AccessResolver::class)->withoutVisibilityScope(function () use ($teamId, $usesRepository): Collection {
            $applications = Application::query()
                ->whereRelation('environment.project', 'team_id', $teamId)
                ->when($this->exists, fn ($query) => $query->whereKeyNot($this->id))
                ->where(fn ($query) => $query->whereNotNull('docker_registry_image_name')->orWhere('build_pack', 'dockercompose'))
                ->get()
                ->filter(fn (Application $other) => $other->build_pack === 'dockercompose'
                    ? collect($other->composeImages())->contains($usesRepository)
                    : $usesRepository($other->docker_registry_image_name));
            $databases = collect(STANDALONE_DATABASE_MODELS)
                ->flatMap(fn (string $class) => $class::query()->whereRelation('environment.project', 'team_id', $teamId)->get())
                ->filter(fn (Model $database) => $usesRepository($database->image));
            $serviceResources = collect([ServiceApplication::class, ServiceDatabase::class])
                ->flatMap(fn (string $class) => $class::query()->with('service')->whereRelation('service.environment.project', 'team_id', $teamId)->get())
                ->filter(fn (Model $resource) => $usesRepository(ResourceScans::configuredImage($resource)));

            return $applications->concat($databases)->concat($serviceResources)->values();
        });
    }

    /**
     * The policies of service applications and databases ask the session user, so check their service for $user.
     */
    private static function canUpdateImageResource(User $user, Model $resource): bool
    {
        $target = $resource instanceof ServiceApplication || $resource instanceof ServiceDatabase ? $resource->service : $resource;

        return $target !== null && $user->can('update', $target);
    }

    public function imageReplacementOutsideAccessMessage(): string
    {
        return "A resource that a member with access to this application cannot change uses the Docker image {$this->docker_registry_image_name}. "
            .'Set a different Docker image name, or give the member access to that resource.';
    }

    /**
     * The images that the services of the Compose file run, from the raw and the parsed file. Variables in an image
     * (`registry.example.com/app:${TAG:-latest}`) get the values of the application and of its previews.
     *
     * @return list<string>
     */
    public function composeImages(): array
    {
        $images = collect([$this->docker_compose_raw, $this->docker_compose])
            ->filter(fn ($compose) => is_string($compose) && filled($compose))
            ->flatMap(function (string $compose): array {
                try {
                    $services = data_get(parseDockerComposeYaml($compose), 'services');
                } catch (\Throwable) {
                    return [];
                }

                return is_array($services) ? array_column(array_filter($services, 'is_array'), 'image') : [];
            })
            ->filter(fn ($image) => is_string($image))
            ->unique()
            ->values()
            ->all();

        return collect([false, true])
            ->flatMap(fn (bool $preview): array => ResourceScans::resolveComposeImages($this, $images, $preview))
            ->unique()
            ->values()
            ->all();
    }

    /**
     * The registry repository of an image reference, without its tag and digest.
     */
    public static function imageRepository(string $image): string
    {
        $name = str($image)->trim()->before('@')->value();
        $lastSlash = strrpos($name, '/');
        $tagSeparator = strrpos($name, ':');
        if ($tagSeparator !== false && ($lastSlash === false || $tagSeparator > $lastSlash)) {
            $name = substr($name, 0, $tagSeparator);
        }

        return self::registryRepository($name);
    }

    public function imageOutsideAccessMessage(): string
    {
        return "A resource that you cannot change uses the Docker image {$this->docker_registry_image_name}. Set a different Docker image name.";
    }

    public function sharedImageNameMessage(Application $otherApplication): string
    {
        $owner = Gate::allows('view', $otherApplication)
            ? "The application {$otherApplication->name}"
            : 'Another application of this team';

        return "{$owner} also builds the Docker image {$this->docker_registry_image_name}. "
            .'Coolify tags each build with the commit SHA (latest for a Dockerfile set in Coolify, pr-<id>-<commit> for previews) and pushes the Docker image tag only in addition. '
            .'A different Docker image tag does not keep the images apart, so one application can run the image of the other. '
            ."Set a different Docker image name for each application in the General settings, for example {$this->docker_registry_image_name}-staging.";
    }

    public function serviceType()
    {
        $found = str(collect(SPECIFIC_SERVICES)->filter(function ($service) {
            return str($this->image)->before(':')->value() === $service;
        })->first());
        if ($found->isNotEmpty()) {
            return $found;
        }

        return null;
    }

    public function main_port()
    {
        return $this->settings->is_static ? [80] : $this->ports_exposes_array;
    }

    /**
     * Ports declared by the selected Compose service, or exposed and previously used application ports.
     *
     * @return list<int>
     */
    public function availableInternalPorts(?string $serviceName = null): array
    {
        if ($this->build_pack === 'dockercompose') {
            return dockerComposeServicePorts($this->docker_compose_raw, $serviceName);
        }

        $ports = collect($this->settings?->is_static ? [80] : $this->ports_exposes_array)
            ->filter(fn (mixed $port): bool => is_numeric($port) && (int) $port > 0)
            ->map(fn (mixed $port): int => (int) $port);

        foreach ($this->domain_port_overrides ?? [] as $port) {
            if (is_numeric($port) && (int) $port > 0) {
                $ports->push((int) $port);
            }
        }

        foreach (explode(',', (string) $this->fqdn) as $url) {
            $url = trim($url);
            if ($url === '') {
                continue;
            }
            $legacyPort = DomainUrlParts::split($url)['port'] ?? '';
            if ($legacyPort !== '' && is_numeric($legacyPort) && (int) $legacyPort > 0) {
                $ports->push((int) $legacyPort);
            }
        }

        return $ports->unique()->sort()->values()->all();
    }

    public function portRequiresConfirmation(?int $port, ?string $serviceName = null): bool
    {
        if ($port === null || $port <= 0) {
            return false;
        }

        return ! in_array($port, $this->availableInternalPorts($serviceName), true);
    }

    public function detectPortFromEnvironment(?bool $isPreview = false): ?int
    {
        $envVars = $isPreview
            ? $this->environment_variables_preview
            : $this->environment_variables;

        $portVar = $envVars->firstWhere('key', 'PORT');

        if ($portVar && $portVar->real_value) {
            $portValue = trim($portVar->real_value);
            if (is_numeric($portValue)) {
                return (int) $portValue;
            }
        }

        return null;
    }

    public function environment_variables()
    {
        return $this->morphMany(EnvironmentVariable::class, 'resourceable')
            ->where('is_preview', false);
    }

    public function runtime_environment_variables()
    {
        return $this->morphMany(EnvironmentVariable::class, 'resourceable')
            ->where('is_preview', false)
            ->withoutBuildOnlyBuildpackControlVariables();
    }

    public function nixpacks_environment_variables()
    {
        return $this->morphMany(EnvironmentVariable::class, 'resourceable')
            ->where('is_preview', false)
            ->where('key', 'like', 'NIXPACKS_%');
    }

    public function railpack_environment_variables()
    {
        return $this->morphMany(EnvironmentVariable::class, 'resourceable')
            ->where('is_preview', false)
            ->where('key', 'like', 'RAILPACK_%');
    }

    public function environment_variables_preview()
    {
        return $this->morphMany(EnvironmentVariable::class, 'resourceable')
            ->where('is_preview', true);
    }

    /**
     * IDs of preview variables that have the production value: automatic copies of a production variable that
     * the user did not change, and preview variables with the same value as the production variable with the
     * same key. An automatic copy stays in the list after production changes (for example a rotated secret),
     * because the old production value can still be valid. Empty values do not count, because they hold no
     * production data. Give $previewIds to check only those preview variables.
     *
     * @param  array<int, int>|null  $previewIds
     * @return array<int, int>
     */
    public function previewEnvironmentVariableIdsWithProductionValues(?array $previewIds = null): array
    {
        if ($previewIds === []) {
            return [];
        }

        $previewVariables = $this->environment_variables_preview()
            ->when($previewIds !== null, fn ($query) => $query->whereKey($previewIds))
            ->get()
            ->reject(fn (EnvironmentVariable $env) => blank($env->value));

        if ($previewVariables->isEmpty()) {
            return [];
        }

        $productionVariables = $this->environment_variables()
            ->whereIn('key', $previewVariables->pluck('key')->unique()->values()->all())
            ->get()
            ->reject(fn (EnvironmentVariable $env) => blank($env->value))
            ->keyBy('key');

        // Shared variable references count by their resolved value, so a preview cannot get a production secret through them.
        return $previewVariables
            ->filter(fn (EnvironmentVariable $env) => $env->is_production_value_copy || $env->hasSameValueAs($productionVariables->get($env->key)))
            ->pluck('id')
            ->all();
    }

    public function runtime_environment_variables_preview()
    {
        return $this->morphMany(EnvironmentVariable::class, 'resourceable')
            ->where('is_preview', true)
            ->withoutBuildOnlyBuildpackControlVariables();
    }

    public function nixpacks_environment_variables_preview()
    {
        return $this->morphMany(EnvironmentVariable::class, 'resourceable')
            ->where('is_preview', true)
            ->where('key', 'like', 'NIXPACKS_%');
    }

    public function railpack_environment_variables_preview()
    {
        return $this->morphMany(EnvironmentVariable::class, 'resourceable')
            ->where('is_preview', true)
            ->where('key', 'like', 'RAILPACK_%');
    }

    public function scheduled_tasks(): HasMany
    {
        return $this->hasMany(ScheduledTask::class)->orderBy('name', 'asc');
    }

    public function private_key()
    {
        return $this->belongsTo(PrivateKey::class);
    }

    public function environment()
    {
        return $this->belongsTo(Environment::class);
    }

    public function previews()
    {
        return $this->hasMany(ApplicationPreview::class)->orderBy('pull_request_id', 'desc');
    }

    public function deployment_queue()
    {
        return $this->hasMany(ApplicationDeploymentQueue::class);
    }

    public function destination()
    {
        return $this->morphTo();
    }

    public function source()
    {
        return $this->morphTo();
    }

    public function isDeploymentInprogress()
    {
        $deployments = ApplicationDeploymentQueue::where('application_id', $this->id)->whereIn('status', [ApplicationDeploymentStatus::IN_PROGRESS, ApplicationDeploymentStatus::QUEUED])->count();
        if ($deployments > 0) {
            return true;
        }

        return false;
    }

    public function get_last_successful_deployment(array $columns = ['*'])
    {
        return ApplicationDeploymentQueue::where('application_id', $this->id)->where('status', ApplicationDeploymentStatus::FINISHED->value)->where('pull_request_id', 0)->orderByDesc('created_at')->orderByDesc('id')->first($columns);
    }

    public function hasDeploymentsInLastDays(int $days = 7): bool
    {
        return ApplicationDeploymentQueue::where('application_id', $this->id)->where('created_at', '>=', now()->subDays($days))->exists();
    }

    /**
     * @param  array<int, string>  $filters
     * @return array{count: int, deployments: Collection<int, ApplicationDeploymentQueue>}
     */
    public function deployments(
        int $skip = 0,
        int $take = 10,
        ?string $pullRequestId = null,
        ?string $search = null,
        array $filters = [],
        string $sort = 'newest',
        array $columns = ['*'],
    ): array {
        $deployments = ApplicationDeploymentQueue::query()
            ->where('application_id', $this->id);

        if ($pullRequestId) {
            $deployments->where('pull_request_id', $pullRequestId);
        }

        $search = trim((string) $search);
        if ($search !== '') {
            $normalizedSearch = Str::lower($search);
            $statusAliases = [
                'success' => ApplicationDeploymentStatus::FINISHED->value,
                'in progress' => ApplicationDeploymentStatus::IN_PROGRESS->value,
                'cancelled' => ApplicationDeploymentStatus::CANCELLED_BY_USER->value,
            ];

            $deployments->where(function ($query) use ($search, $normalizedSearch, $statusAliases) {
                $query
                    ->whereLike('deployment_uuid', "%{$search}%")
                    ->orWhereLike('commit', "%{$search}%")
                    ->orWhereLike('commit_message', "%{$search}%")
                    ->orWhereLike('server_name', "%{$search}%")
                    ->orWhereLike('status', "%{$search}%");

                if (isset($statusAliases[$normalizedSearch])) {
                    $query->orWhere('status', $statusAliases[$normalizedSearch]);
                }

                if (is_numeric($search) && (int) $search > 0) {
                    $query->orWhere('pull_request_id', (int) $search);
                }

                match ($normalizedSearch) {
                    'pull request', 'pull requests', 'pr' => $query->orWhere('pull_request_id', '>', 0),
                    'webhook', 'webhooks' => $query->orWhere('is_webhook', true),
                    'rollback', 'rollbacks' => $query->orWhere('rollback', true),
                    'api' => $query->orWhere('is_api', true),
                    'mcp' => $query->orWhere('is_mcp', true),
                    'manual' => $query->orWhere(function ($sourceQuery) {
                        $sourceQuery
                            ->where('pull_request_id', '<=', 0)
                            ->where('is_webhook', false)
                            ->where('rollback', false)
                            ->where('is_api', false)
                            ->where('is_mcp', false);
                    }),
                    default => null,
                };
            });
        }

        $statusFilters = collect($filters)
            ->filter(fn (string $filter) => Str::startsWith($filter, 'status:'))
            ->map(fn (string $filter) => Str::after($filter, 'status:'));
        if ($statusFilters->isNotEmpty()) {
            $deployments->whereIn('status', $statusFilters);
        }

        $sourceFilters = collect($filters)
            ->filter(fn (string $filter) => Str::startsWith($filter, 'source:'))
            ->map(fn (string $filter) => Str::after($filter, 'source:'));
        if ($sourceFilters->isNotEmpty()) {
            $deployments->where(function ($query) use ($sourceFilters) {
                foreach ($sourceFilters as $source) {
                    $query->orWhere(function ($sourceQuery) use ($source) {
                        match ($source) {
                            'pull-request' => $sourceQuery->where('pull_request_id', '>', 0),
                            'webhook' => $sourceQuery->where('pull_request_id', '<=', 0)->where('is_webhook', true),
                            'rollback' => $sourceQuery->where('pull_request_id', '<=', 0)->where('is_webhook', false)->where('rollback', true),
                            'api' => $sourceQuery->where('pull_request_id', '<=', 0)->where('is_webhook', false)->where('rollback', false)->where('is_api', true),
                            'mcp' => $sourceQuery->where('pull_request_id', '<=', 0)->where('is_webhook', false)->where('rollback', false)->where('is_mcp', true),
                            'manual' => $sourceQuery->where('pull_request_id', '<=', 0)->where('is_webhook', false)->where('rollback', false)->where('is_api', false)->where('is_mcp', false),
                            default => $sourceQuery->where('id', -1),
                        };
                    });
                }
            });
        }

        $serverFilters = collect($filters)
            ->filter(fn (string $filter) => Str::startsWith($filter, 'server:'))
            ->map(fn (string $filter) => Str::after($filter, 'server:'))
            ->filter(fn (string $serverId) => ctype_digit($serverId))
            ->map(fn (string $serverId) => (int) $serverId);
        if ($serverFilters->isNotEmpty()) {
            $deployments->whereIn('server_id', $serverFilters);
        }

        $count = $deployments->count();
        $deployments = $deployments
            ->orderBy('created_at', $sort === 'oldest' ? 'asc' : 'desc')
            ->orderBy('id', $sort === 'oldest' ? 'asc' : 'desc')
            ->skip($skip)
            ->take($take)
            ->get($columns);

        return [
            'count' => $count,
            'deployments' => $deployments,
        ];
    }

    public function get_deployment(string $deployment_uuid)
    {
        return Activity::where('subject_id', $this->id)->where('properties->type_uuid', '=', $deployment_uuid)->first();
    }

    public function isDeployable(): bool
    {
        if ($this->settings->is_auto_deploy_enabled) {
            return true;
        }

        return false;
    }

    public function isPRDeployable(): bool
    {
        if ($this->settings->is_preview_deployments_enabled) {
            return true;
        }

        return false;
    }

    public function deploymentType()
    {
        $privateKeyId = data_get($this, 'private_key_id');

        // Real private key (id > 0) always takes precedence
        if ($privateKeyId !== null && $privateKeyId > 0) {
            return 'deploy_key';
        }

        // GitHub/GitLab App source
        if (data_get($this, 'source')) {
            return 'source';
        }

        // Localhost key (id = 0) when no source is configured
        if ($privateKeyId === 0) {
            return 'deploy_key';
        }

        return 'other';
    }

    /**
     * Stops git commands when the application points to a Git source row that does not exist (for example after an
     * incomplete database restore). Without this check, git gets only the repository path and fails with
     * "does not appear to be a git repository".
     *
     * @throws RuntimeException
     */
    private function ensureGitSourceExists(): void
    {
        if ($this->deploymentType() !== 'other' || blank($this->source_type) || is_null($this->source_id)) {
            return;
        }

        $sourceName = match ($this->source_type) {
            GithubApp::class => 'GitHub App',
            GitlabApp::class => 'GitLab App',
            GiteaApp::class => 'Gitea App',
            default => class_basename($this->source_type),
        };

        throw new RuntimeException("The Git source of this application ({$sourceName} with ID {$this->source_id}) does not exist. Select a Git source on the Source page of the application, then deploy again.");
    }

    public function could_set_build_commands(): bool
    {
        if ($this->build_pack === 'nixpacks' || $this->build_pack === 'railpack') {
            return true;
        }

        return false;
    }

    public function hasConfigurationPage(string $routeName): bool
    {
        return ! $this->is_archive_source || ! Str::startsWith($routeName, self::ARCHIVE_SITE_HIDDEN_ROUTES);
    }

    public function git_based(): bool
    {
        if ($this->dockerfile || $this->is_archive_source) {
            return false;
        }
        if ($this->build_pack === 'dockerimage') {
            return false;
        }

        return true;
    }

    public function isHealthcheckDisabled(): bool
    {
        if (data_get($this, 'health_check_enabled') === false) {
            return true;
        }

        return false;
    }

    public function workdir()
    {
        return application_configuration_dir()."/{$this->uuid}";
    }

    /**
     * The folder on the server of one deployment: the application folder, or the own folder of a preview. A preview
     * keeps its checkout, Compose file and .env there, so it never replaces the files of the application.
     */
    public function deploymentWorkdir(int $pullRequestId = 0): string
    {
        return addPreviewDeploymentSuffix($this->workdir(), $pullRequestId);
    }

    public function isLogDrainEnabled()
    {
        return data_get($this, 'settings.is_log_drain_enabled', false);
    }

    public function isConfigurationChanged(bool $save = false)
    {
        $configurationDiff = $this->pendingDeploymentConfigurationDiff();

        if ($save) {
            $this->markDeploymentConfigurationApplied();
        }

        return $configurationDiff->isChanged();
    }

    public function pendingDeploymentConfigurationDiff(): ConfigurationDiff
    {
        $previousSnapshot = $this->get_last_successful_deployment()?->configuration_snapshot;

        if (! $previousSnapshot) {
            return ConfigurationDiff::legacy();
        }

        return app(ConfigurationDiffer::class)->diff(ApplicationConfigurationSnapshot::withoutPreviewVolumes($previousSnapshot, $this), $this->deploymentConfigurationSnapshot());
    }

    /**
     * Why the image of a commit on the server can differ from the last successful deployment, although no build setting
     * changed since then. Null when the image can be used again.
     */
    public function outdatedImageReason(string $commit, int $serverId): ?string
    {
        $lastDeployment = $this->get_last_successful_deployment(['id', 'configuration_snapshot']);
        // Compose images have a label with their build inputs.
        if (! $lastDeployment || $this->build_pack === 'dockercompose') {
            return null;
        }

        $deployments = $this->deployment_queue()
            ->where('server_id', $serverId)
            ->where('pull_request_id', 0)
            ->where('commit', $commit);

        // A build replaces the image of the commit before the new container starts.
        $isReplaced = (clone $deployments)
            ->where('id', '>', $lastDeployment->id)
            ->whereIn('status', [ApplicationDeploymentStatus::FAILED->value, ApplicationDeploymentStatus::CANCELLED_BY_USER->value])
            ->exists();
        if ($isReplaced) {
            return 'a later deployment of this commit did not finish';
        }

        // An older version deployed changes of these settings without a build. The next deployment stores the new impact.
        $previousImpacts = ApplicationConfigurationSnapshot::impacts($lastDeployment->configuration_snapshot ?? []);
        $newBuildSettings = collect(ApplicationConfigurationSnapshot::impacts($this->deploymentConfigurationSnapshot()))
            ->filter(fn (string $impact, string $key): bool => $impact === 'build' && ($previousImpacts[$key] ?? null) === 'redeploy');
        if ($newBuildSettings->isEmpty()) {
            return null;
        }

        $change = (clone $deployments)
            ->where('status', ApplicationDeploymentStatus::FINISHED->value)
            ->whereNotNull('configuration_diff')
            ->select(['id', 'configuration_diff'])
            ->lazyById(50)
            ->flatMap(fn (ApplicationDeploymentQueue $deployment): array => data_get($deployment->configuration_diff, 'changes', []))
            ->first(fn (array $change): bool => $change['impact'] === 'redeploy' && $newBuildSettings->has($change['key']));

        return $change ? "the image can have an outdated {$change['label']}" : null;
    }

    /**
     * Whether the last successful deployment that used a build server had the build settings of now.
     */
    public function builtOnBuildServerWithCurrentSettings(): bool
    {
        $deployment = $this->deployment_queue()
            ->where('status', ApplicationDeploymentStatus::FINISHED->value)
            ->where('pull_request_id', 0)
            ->whereNotNull('build_server_id')
            ->where('rollback', false)
            ->orderByDesc('created_at')
            ->orderByDesc('id')
            ->first();

        return $deployment?->configuration_snapshot !== null
            && $this->hasBuildSettingsOf($deployment->configuration_snapshot)
            && ! $this->previewBuildVariablesChangedSince($deployment);
    }

    /**
     * Whether the application still has the build settings of a snapshot, for previews too: a production deployment also
     * approves the settings of the next preview. An older snapshot without the preview variables approves nothing.
     *
     * @param  array<string, mixed>  $snapshot
     */
    public function hasBuildSettingsOf(array $snapshot): bool
    {
        $current = $this->deploymentConfigurationSnapshot();

        return data_get($snapshot, 'preview_build_hash') === $current['preview_build_hash']
            && ! app(ConfigurationDiffer::class)->diff(ApplicationConfigurationSnapshot::withoutPreviewVolumes($snapshot, $this), $current)->reachesBuilder();
    }

    /**
     * The preview variables that can have an effect on the server that builds.
     *
     * @return Collection<int, EnvironmentVariable>
     */
    public function previewBuildVariables(): Collection
    {
        return $this->environment_variables_preview()->whereNotIn('key', EnvironmentVariable::DEPLOYMENT_VARIABLES)->get()
            ->filter(fn (EnvironmentVariable $variable): bool => $variable->is_buildtime || str($variable->key)->startsWith(['NIXPACKS', 'RAILPACK']));
    }

    /**
     * A push checks the preview variables too: its deployment would be the last one, and hide the change from the next
     * preview. The hash in the snapshot also finds removed variables. The times find a change while the deployment waited
     * in the queue.
     */
    private function previewBuildVariablesChangedSince(ApplicationDeploymentQueue $deployment): bool
    {
        $variables = $this->previewBuildVariables();
        if ($variables->contains(fn (EnvironmentVariable $variable): bool => $variable->updated_at >= $deployment->created_at)) {
            return true;
        }

        // A member with access to a project or an environment can change its shared variables.
        return $variables->contains(fn (EnvironmentVariable $variable): bool => preg_match(SHARED_VARIABLE_REFERENCE_PATTERN, (string) $variable->value) === 1)
            && SharedEnvironmentVariable::query()
                ->where(fn (Builder $query) => $query->where('project_id', $this->environment->project_id)->orWhere('environment_id', $this->environment_id))
                ->where('updated_at', '>=', $deployment->created_at)
                ->exists();
    }

    /**
     * The commit (or Docker image tag) that a restart deploys: the one of the last successful deployment,
     * so a restart keeps a rollback and does not deploy newer commits of the branch. Null when the
     * source changed since that deployment, or when it is unknown, so the restart uses the settings.
     */
    public function restartCommit(): ?string
    {
        $commit = $this->get_last_successful_deployment(['commit'])?->commit;
        if (blank($commit) || $commit === 'HEAD') {
            return null;
        }

        $diff = $this->pendingDeploymentConfigurationDiff();
        $sourceChanged = $diff->isLegacyFallback() || collect($diff->changes())->contains(
            fn (array $change): bool => $change['section'] === 'source'
                || in_array($change['key'], ['runtime.docker_registry_image_name', 'runtime.docker_registry_image_tag'], true)
        );

        return $sourceChanged ? null : $commit;
    }

    public function hasPendingDeploymentConfigurationChanges(): bool
    {
        return $this->pendingDeploymentConfigurationDiff()->isChanged();
    }

    public function deploymentConfigurationSnapshot(): array
    {
        return (new ApplicationConfigurationSnapshot($this))->toArray();
    }

    public function deploymentConfigurationHash(): string
    {
        return ApplicationConfigurationSnapshot::hashSnapshot($this->deploymentConfigurationSnapshot());
    }

    /**
     * @param  array<string, mixed>|null  $snapshotAtStart  stored instead of the configuration of now when a user changed the
     *                                                      build settings during the deployment
     */
    public function markDeploymentConfigurationApplied(?ApplicationDeploymentQueue $deployment = null, ?array $snapshotAtStart = null): void
    {
        $this->refresh();

        if (! $deployment) {
            $this->forceFill(['config_hash' => $this->deploymentConfigurationHash()])->save();

            return;
        }

        $snapshot = $this->deploymentConfigurationSnapshot();
        if ($snapshotAtStart !== null) {
            if (app(ConfigurationDiffer::class)->diff($snapshotAtStart, $snapshot)->reachesBuilder()) {
                $snapshot = $snapshotAtStart;
            }
            $snapshot['preview_build_hash'] = data_get($snapshotAtStart, 'preview_build_hash');
        }
        $hash = ApplicationConfigurationSnapshot::hashSnapshot($snapshot);

        $previousDeployment = ApplicationDeploymentQueue::query()
            ->where('application_id', $this->id)
            ->where('status', ApplicationDeploymentStatus::FINISHED->value)
            ->where('pull_request_id', $deployment->pull_request_id ?? 0)
            ->where('id', '!=', $deployment->id)
            ->whereNotNull('configuration_snapshot')
            ->orderByDesc('created_at')
            ->orderByDesc('id')
            ->first();

        $deployment->update([
            'configuration_hash' => $hash,
            'configuration_snapshot' => $snapshot,
            'configuration_diff' => $previousDeployment?->configuration_snapshot
                ? app(ConfigurationDiffer::class)->diff(ApplicationConfigurationSnapshot::withoutPreviewVolumes($previousDeployment->configuration_snapshot, $this), $snapshot)->toArray()
                : null,
        ]);

        $this->forceFill(['config_hash' => $hash])->save();
    }

    public function customRepository()
    {
        return convertGitUrl($this->git_repository, $this->deploymentType(), $this->source);
    }

    /**
     * The host and port that git connects to over SSH, or null when the repository does not use SSH.
     *
     * @return array{host: string, port: int}|null
     */
    public function gitSshHost(): ?array
    {
        ['repository' => $repository, 'port' => $port] = $this->customRepository();
        if (str_contains($repository, '://')) {
            $url = parse_url($repository) ?: [];
            if (($url['scheme'] ?? null) !== 'ssh') {
                return null;
            }
            $host = $url['host'] ?? null;
        } else {
            $host = parseScpStyleGitUrl($repository)['host'] ?? null;
        }
        if ($this->deploymentType() === 'source' && filled($this->source?->custom_port)) {
            $port = $this->source->custom_port;
        }
        $host = trim((string) $host, '[]');
        if (preg_match('/\A[A-Za-z0-9._:][A-Za-z0-9._:-]*\z/', $host) !== 1 || ! is_numeric($port)) {
            return null;
        }

        return ['host' => $host, 'port' => (int) $port];
    }

    /**
     * The SSH hosts whose keys "Fetch current host key" reads: the repository host and the hosts of the
     * saved keys (for example submodule hosts), without the hosts of gitHostsWithPublishedKeys().
     *
     * @return list<array{host: string, port: int}>
     */
    public function gitSshHostsToScan(): array
    {
        $hosts = array_filter([$this->gitSshHost()]);
        foreach (gitKnownHostsLines($this->git_ssh_known_hosts) as $line) {
            $entry = explode(',', explode(' ', $line)[0])[0];
            $hosts[] = preg_match('/\A\[(.+)\]:([0-9]+)\z/', $entry, $match) === 1
                ? ['host' => $match[1], 'port' => (int) $match[2]]
                : ['host' => $entry, 'port' => 22];
        }

        return collect($hosts)
            ->filter(fn (array $host) => preg_match('/\A[A-Za-z0-9._:][A-Za-z0-9._:-]*\z/', $host['host']) === 1
                && ! in_array(strtolower($host['host']), gitHostsWithPublishedKeys(), true))
            ->unique(fn (array $host) => strtolower($host['host']).':'.$host['port'])
            ->values()
            ->all();
    }

    /**
     * Reads the SSH host keys that the hosts of gitSshHostsToScan() send now, from where the deployment helper
     * container runs: a build server when the application builds on one, else the server of the application
     * on the Docker network of the destination. The first server that reads keys is used.
     *
     * @return list<string> known_hosts lines
     */
    public function fetchGitSshHostKeys(): array
    {
        $hosts = $this->gitSshHostsToScan();
        if ($hosts === []) {
            return [];
        }
        $image = escapeshellarg(coolifyHelperImage().':'.getHelperVersion());
        $server = $this->destination->server;
        $targets = $this->buildServerCandidates($server)
            ->map(fn (Server $buildServer) => [$buildServer, ''])
            ->push([$server, '--network '.escapeshellarg($this->destination->network).' ']);
        foreach ($targets as [$target, $network]) {
            $commands = array_map(
                fn (array $host) => "docker run --rm {$network}--entrypoint ssh-keyscan {$image} -T 10 -p {$host['port']} -- ".escapeshellarg($host['host']).' 2>/dev/null || true',
                $hosts,
            );
            $lines = gitKnownHostsLines(instant_remote_process($commands, $target, false));
            if ($lines !== []) {
                return $lines;
            }
        }

        return [];
    }

    public function generateBaseDir(string $uuid)
    {
        return "/artifacts/{$uuid}";
    }

    public function dirOnServer()
    {
        return application_configuration_dir()."/{$this->uuid}";
    }

    /**
     * @param  string|null  $untrustedSshCommand  For an untrusted source: the SSH command without a key, for the steps that read the
     *                                            checked-out content (checkout, submodules, Git LFS). Only the fetch from origin uses the key.
     */
    public function setGitImportSettings(string $deployment_uuid, string $git_clone_command, bool $public = false, ?string $commit = null, ?string $gitSshCommand = null, ?string $git_ssh_command = null, ?string $gitConfigOptions = null, ?string $baseDir = null, bool $onlyCheckout = false, ?string $untrustedSshCommand = null)
    {
        // The folder the repository was cloned into; a checkout on the server passes its own folder.
        $baseDir ??= $this->generateBaseDir($deployment_uuid);
        $escapedBaseDir = escapeshellarg($baseDir);
        $isShallowCloneEnabled = $this->settings?->is_git_shallow_clone_enabled ?? false;
        $gitCommand = $gitConfigOptions ? "git {$gitConfigOptions}" : 'git';

        $resolvedGitSshCommand = $git_ssh_command ?? $gitSshCommand;
        $sshCommand = $resolvedGitSshCommand
            ? (str_starts_with($resolvedGitSshCommand, 'GIT_SSH_COMMAND=')
                ? $resolvedGitSshCommand
                : 'GIT_SSH_COMMAND="'.$resolvedGitSshCommand.'"')
            : 'GIT_SSH_COMMAND="'.gitSshCommand($deployment_uuid).'"';
        $contentSshCommand = $untrustedSshCommand === null ? $sshCommand : 'GIT_SSH_COMMAND="'.$untrustedSshCommand.'"';

        $git_clone_command = $this->gitLfsSkipSmudgePrefix($onlyCheckout).$git_clone_command;

        // Use the explicitly passed commit (e.g. from rollback), falling back to the application's git_commit_sha.
        // Invalid refs will cause the git checkout/fetch command to fail on the remote server.
        $commitToUse = $commit ?? $this->git_commit_sha;

        if ($commitToUse !== 'HEAD') {
            $escapedCommit = escapeshellarg($commitToUse);
            // If shallow clone is enabled and we need a specific commit,
            // we need to fetch that specific commit with depth=1.
            // A remote cannot fetch a short SHA (Bitbucket sends one for pull requests),
            // so fetch the tip of each branch and let the checkout expand it. When the
            // commit is not a branch tip, fetch the full history of the branches.
            if ($isShallowCloneEnabled) {
                $checkoutCommand = ($untrustedSshCommand === null ? '' : "{$contentSshCommand} ")."{$gitCommand} -c advice.detachedHead=false checkout {$escapedCommit} >/dev/null 2>&1";
                if (preg_match('/\A[0-9a-fA-F]{7,39}\z/', $commitToUse) === 1) {
                    $branchesRefspec = escapeshellarg('+refs/heads/*:refs/remotes/origin/*');
                    $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && echo 'Fetching the commit.' && {$sshCommand} {$gitCommand} fetch --depth=1 origin {$branchesRefspec} && ({$checkoutCommand} || (echo 'The commit is not a branch tip. Fetching the full history.' && {$sshCommand} {$gitCommand} fetch --unshallow origin {$branchesRefspec} && {$checkoutCommand}))";
                } else {
                    $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && echo 'Fetching the commit.' && {$sshCommand} {$gitCommand} fetch --depth=1 origin {$escapedCommit} && {$checkoutCommand}";
                }
            } else {
                // A commit that no branch contains (a fork pull request commit) is fetched by its SHA.
                $checkoutCommand = ($untrustedSshCommand === null ? '' : "{$contentSshCommand} ")."{$gitCommand} -c advice.detachedHead=false checkout {$escapedCommit} >/dev/null 2>&1";
                $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && ({$checkoutCommand} || ({$sshCommand} {$gitCommand} fetch origin {$escapedCommit} && {$checkoutCommand}))";
            }
        }
        // A checkout that only reads files (the Compose file) needs neither submodules nor LFS objects.
        // An untrusted source updates its submodules after the checkout of the pull request (buildGitCheckoutCommand()).
        if ($this->settings->is_git_submodules_enabled && ! $onlyCheckout && $untrustedSshCommand === null) {
            // Check if .gitmodules file exists before running submodule commands
            $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && if [ -f .gitmodules ]; then";
            if ($public) {
                $git_clone_command = "{$git_clone_command} sed -i \"s#[A-Za-z0-9._-]*@\(.*\):#https://\\1/#g\" {$escapedBaseDir}/.gitmodules || true &&";
            }
            // Add shallow submodules flag if shallow clone is enabled
            $submoduleFlags = $isShallowCloneEnabled ? '--depth=1' : '';
            $git_clone_command = "{$git_clone_command} echo 'Updating submodules.' && {$gitCommand} submodule sync && {$contentSshCommand} {$gitCommand} submodule update --init --recursive {$submoduleFlags}; fi";
        }
        // `git lfs pull` opens an SSH session even without LFS files, which can hang on hosts
        // without LFS over SSH (Azure DevOps). `git lfs ls-files` is offline.
        if ($this->settings->is_git_lfs_enabled && ! $onlyCheckout) {
            $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && if {$gitCommand} lfs ls-files -n | grep -q .; then echo 'Downloading Git LFS objects.' && {$contentSshCommand} {$gitCommand} lfs pull; fi";
        }

        return $git_clone_command;
    }

    public function getGitRemoteStatus(string $deployment_uuid)
    {
        try {
            ['commands' => $lsRemoteCommand] = $this->generateGitLsRemoteCommands(deployment_uuid: $deployment_uuid, exec_in_docker: false);
            // Only the branch: without a ref, ls-remote lists every branch, tag, and pull request ref of the repository.
            $branchRef = escapeshellarg('refs/heads/'.$this->git_branch);
            instant_remote_process([$this->serverGitSshSetupPrefix($deployment_uuid).$this->gitCommandsAsShellCommand($lsRemoteCommand).' '.$branchRef], $this->destination->server, true);

            return [
                'is_accessible' => true,
                'error' => null,
            ];
        } catch (RuntimeException $ex) {
            return [
                'is_accessible' => false,
                'error' => $ex->getMessage(),
            ];
        }
    }

    public function generateGitLsRemoteCommands(string $deployment_uuid, bool $exec_in_docker = true)
    {
        $this->ensureGitSourceExists();
        $branch = $this->git_branch;
        ['repository' => $customRepository, 'port' => $customPort] = $this->customRepository();
        $commands = collect([]);
        $customSshKeyLocation = "/root/.ssh/id_rsa_coolify_{$deployment_uuid}";
        // `--` ends the options, so a repository value that starts with `-` is not read as a git option.
        $base_command = 'git ls-remote --';

        if ($this->deploymentType() === 'source') {
            $source_html_url = data_get($this, 'source.html_url');

            if ($this->source->getMorphClass() == 'App\Models\GithubApp') {
                $url = parse_url(filter_var($source_html_url, FILTER_SANITIZE_URL)) ?: [];
                $source_html_url_host = $url['host'] ?? '';
                $source_html_url_scheme = $url['scheme'] ?? '';
                $escapedCustomRepository = escapeshellarg($customRepository);
                if ($this->source->is_public) {
                    $escapedRepoUrl = escapeshellarg("{$this->source->html_url}/{$customRepository}");
                    $fullRepoUrl = "{$this->source->html_url}/{$customRepository}";
                    $base_command = "{$base_command} {$escapedRepoUrl}";
                } else {
                    $github_access_token = generateGithubCloneToken($this->source);
                    $encodedToken = rawurlencode($github_access_token);

                    if ($exec_in_docker) {
                        $repoUrl = "$source_html_url_scheme://x-access-token:$encodedToken@$source_html_url_host/{$customRepository}.git";
                        $escapedRepoUrl = escapeshellarg($repoUrl);
                        $base_command = "{$base_command} {$escapedRepoUrl}";
                        $fullRepoUrl = $repoUrl;
                    } else {
                        $repoUrl = "$source_html_url_scheme://x-access-token:$encodedToken@$source_html_url_host/{$customRepository}";
                        $escapedRepoUrl = escapeshellarg($repoUrl);
                        $base_command = "{$base_command} {$escapedRepoUrl}";
                        $fullRepoUrl = $repoUrl;
                    }
                }

                if ($exec_in_docker) {
                    $commands->push($this->gitCommand(executeInDocker($deployment_uuid, $base_command)));
                } else {
                    $commands->push($this->gitCommand($base_command));
                }

                return [
                    'commands' => $this->gitCommandsAsShellCommand($commands),
                    'branch' => $branch,
                    'fullRepoUrl' => $fullRepoUrl,
                ];
            }

            if (in_array($this->source->getMorphClass(), [GitlabApp::class, GiteaApp::class], true)) {
                $oauthSource = $this->source;
                $isGiteaSource = $oauthSource instanceof GiteaApp;

                if ($oauthSource->isConnected()) {
                    $url = parse_url(filter_var($source_html_url, FILTER_SANITIZE_URL)) ?: [];
                    $source_html_url_host = $this->urlHostWithPort($url);
                    $source_html_url_scheme = $url['scheme'] ?? '';
                    $token = $isGiteaSource ? generateGiteaCloneToken($oauthSource) : generateGitlabCloneToken($oauthSource);
                    $encodedToken = rawurlencode($token);
                    $pathPrefix = rtrim($url['path'] ?? '', '/');
                    $repoUrl = "{$source_html_url_scheme}://oauth2:{$encodedToken}@{$source_html_url_host}{$pathPrefix}/{$customRepository}.git";
                    $escapedRepoUrl = escapeshellarg($repoUrl);
                    $fullRepoUrl = $repoUrl;
                    $base_command = "{$base_command} {$escapedRepoUrl}";

                    if ($exec_in_docker) {
                        $commands->push(executeInDocker($deployment_uuid, $base_command));
                    } else {
                        $commands->push($base_command);
                    }

                    return [
                        'commands' => $commands->implode(' && '),
                        'branch' => $branch,
                        'fullRepoUrl' => $fullRepoUrl,
                    ];
                }

                $private_key = ($isGiteaSource ? giteaAppPrivateKey($oauthSource) : gitlabAppPrivateKey($oauthSource))?->private_key;

                if ($private_key) {
                    $fullRepoUrl = $customRepository;
                    $private_key = base64_encode($private_key);
                    $gitlabPort = $oauthSource->custom_port ?? 22;
                    $escapedCustomRepository = str_replace("'", "'\\''", $customRepository);
                    $sshCommand = gitSshCommand($deployment_uuid, $gitlabPort, $customSshKeyLocation);
                    $base_command = "GIT_SSH_COMMAND=\"{$sshCommand}\" {$base_command} '{$escapedCustomRepository}'";

                    $commands = $this->gitSshKeySetupCommands($deployment_uuid, $private_key, $exec_in_docker);

                    if ($exec_in_docker) {
                        $commands->push($this->gitCommand(executeInDocker($deployment_uuid, $base_command)));
                    } else {
                        $commands->push($this->gitCommand($base_command));
                    }

                    return [
                        'commands' => $commands,
                        'branch' => $branch,
                        'fullRepoUrl' => $fullRepoUrl,
                    ];
                }

                $fullRepoUrl = $customRepository;
                $escapedCustomRepository = escapeshellarg($customRepository);
                $base_command = "{$base_command} {$escapedCustomRepository}";

                if ($exec_in_docker) {
                    $commands->push($this->gitCommand(executeInDocker($deployment_uuid, $base_command)));
                } else {
                    $commands->push($this->gitCommand($base_command));
                }

                return [
                    'commands' => $this->gitCommandsAsShellCommand($commands),
                    'branch' => $branch,
                    'fullRepoUrl' => $fullRepoUrl,
                ];
            }
        }

        if ($this->deploymentType() === 'deploy_key') {
            $fullRepoUrl = $customRepository;
            $private_key = data_get($this, 'private_key.private_key');
            if (is_null($private_key)) {
                throw new RuntimeException('Private key not found. Please add a private key to the application and try again.');
            }
            $private_key = base64_encode($private_key);
            // When used with executeInDocker (which uses bash -c '...'), we need to escape for bash context
            // Replace ' with '\'' to safely escape within single-quoted bash strings
            $escapedCustomRepository = str_replace("'", "'\\''", $customRepository);
            $sshCommand = gitSshCommand($deployment_uuid, $customPort, $customSshKeyLocation);
            $base_command = "GIT_SSH_COMMAND=\"{$sshCommand}\" {$base_command} '{$escapedCustomRepository}'";

            $commands = $this->gitSshKeySetupCommands($deployment_uuid, $private_key, $exec_in_docker);

            if ($exec_in_docker) {
                $commands->push($this->gitCommand(executeInDocker($deployment_uuid, $base_command)));
            } else {
                $commands->push($this->gitCommand($base_command));
            }

            return [
                'commands' => $commands,
                'branch' => $branch,
                'fullRepoUrl' => $fullRepoUrl,
            ];
        }

        if ($this->deploymentType() === 'other') {
            $fullRepoUrl = $customRepository;
            $escapedCustomRepository = escapeshellarg($customRepository);
            $gitConfigOption = $this->gitHttpsCredentialConfigOption();
            if ($gitConfigOption) {
                $base_command = "git {$gitConfigOption} ls-remote --";
            }
            if ($this->gitUsesSsh()) {
                $sshCommand = gitSshCommand($deployment_uuid, $customPort, '/root/.ssh/id_rsa', identitiesOnly: false);
                $base_command = "GIT_SSH_COMMAND=\"{$sshCommand}\" {$base_command}";
            }
            $base_command = "{$base_command} {$escapedCustomRepository}";

            if ($exec_in_docker) {
                $commands->push($this->gitCommand(executeInDocker($deployment_uuid, $base_command)));
            } else {
                $commands->push($this->gitCommand($base_command));
            }

            return [
                'commands' => $this->gitCommandsAsShellCommand($commands),
                'branch' => $branch,
                'fullRepoUrl' => $fullRepoUrl,
            ];
        }
    }

    /**
     * Tells if the application clones a private repository from a custom Git host over HTTP(S) with a username and a password or token.
     */
    public function usesGitHttpsCredential(): bool
    {
        return filled($this->git_https_password)
            && $this->deploymentType() === 'other'
            && $this->gitHttpsCredentialOrigin() !== null;
    }

    /**
     * The value of the Basic auth header for the HTTPS credential, also used to redact it from logs.
     */
    public function gitHttpsCredentialBasicToken(): ?string
    {
        if (blank($this->git_https_password)) {
            return null;
        }

        return base64_encode(($this->git_https_username ?? '').':'.$this->git_https_password);
    }

    /**
     * A `git -c` option that sends the HTTPS credential as a Basic auth header, only to the host of the repository.
     * Git does not save `-c` options in .git/config, and it passes them on to submodule and Git LFS commands.
     */
    public function gitHttpsCredentialConfigOption(): ?string
    {
        if (! $this->usesGitHttpsCredential()) {
            return null;
        }

        return '-c '.escapeshellarg("http.{$this->gitHttpsCredentialOrigin()}.extraHeader=Authorization: Basic {$this->gitHttpsCredentialBasicToken()}");
    }

    /**
     * `git -c` options that send the token of the source with the git commands, also to submodules on the same host.
     * Submodule URLs in SSH form (`git@host:org/repo.git`, `ssh://git@host/org/repo.git`) are changed to HTTPS too,
     * because the token works only over HTTPS. Git does not save `-c` options in .git/config.
     */
    private function gitTokenUrlRewriteOptions(string $tokenBaseUrl, string $httpsBaseUrl, string $sshHost, ?string $sshUser): string
    {
        $sshUser = filled($sshUser) ? $sshUser : 'git';

        return collect([$httpsBaseUrl, "{$sshUser}@{$sshHost}:", "ssh://{$sshUser}@{$sshHost}/"])
            ->map(fn (string $prefix): string => '-c '.escapeshellarg("url.{$tokenBaseUrl}.insteadOf={$prefix}"))
            ->implode(' ');
    }

    /**
     * `git -c` options that send a credential only to one repository: its path with and without `.git`, which also
     * covers its Git LFS endpoint (`<path>.git/info/lfs`). Git matches `http.<url>` by whole path segments, so
     * submodules and LFS URLs of other repositories on the same host get no credential.
     */
    private function gitRepositoryCredentialOptions(string $repositoryUrl, string $username, string $password): string
    {
        $path = Str::replaceEnd('.git', '', rtrim($repositoryUrl, '/'));
        $header = 'Authorization: Basic '.base64_encode("{$username}:{$password}");

        return collect([$path, "{$path}.git"])
            ->map(fn (string $url): string => '-c '.escapeshellarg("http.{$url}.extraHeader={$header}"))
            ->implode(' ');
    }

    /**
     * The SSH command of an untrusted source for the steps that read its content: it sends no key.
     */
    private function gitSshCommandWithoutKey(string $deploymentUuid): string
    {
        return gitSshCommand($deploymentUuid).' -o IdentityFile=none -o IdentitiesOnly=yes';
    }

    private function gitHttpsCredentialOrigin(): ?string
    {
        $url = parse_url((string) $this->git_repository);
        $scheme = strtolower($url['scheme'] ?? '');
        if (! in_array($scheme, ['http', 'https'], true) || blank($url['host'] ?? null)) {
            return null;
        }
        $port = isset($url['port']) ? ":{$url['port']}" : '';

        return "{$scheme}://{$url['host']}{$port}/";
    }

    private function gitCommand(string $command): array
    {
        return [
            'command' => $command,
            'hidden' => true,
        ];
    }

    /**
     * The helper image installs the Git LFS filter system-wide, so every checkout downloads
     * LFS objects unless the smudge filter is skipped. A checkout that only reads files (the
     * Compose file) never needs LFS objects.
     */
    private function gitLfsSkipSmudgePrefix(bool $onlyCheckout = false): string
    {
        return $this->settings->is_git_lfs_enabled && ! $onlyCheckout ? '' : 'export GIT_LFS_SKIP_SMUDGE=1 && ';
    }

    private function gitCommandsAsShellCommand(Collection|array|string $commands): string
    {
        if (is_string($commands)) {
            return $commands;
        }

        return collect($commands)
            ->map(fn ($command) => data_get($command, 'command') ?? $command[0] ?? $command)
            ->implode(' && ');
    }

    private function gitSshKeySetupCommands(string $deploymentUuid, string $privateKey, bool $execInDocker): Collection
    {
        $customSshKeyLocation = "/root/.ssh/id_rsa_coolify_{$deploymentUuid}";
        $commands = collect([]);

        if (! $execInDocker) {
            $commands->push($this->gitCommand("trap 'rm -f {$customSshKeyLocation} ".gitSshConfigFile($deploymentUuid).' '.gitKnownHostsFile($deploymentUuid)."' EXIT"));
        }

        $commands->push($this->gitCommand($execInDocker ? executeInDocker($deploymentUuid, 'mkdir -p /root/.ssh') : 'mkdir -p /root/.ssh'));
        $commands->push([
            'command' => $execInDocker
                ? executeInDocker($deploymentUuid, "echo '{$privateKey}' | base64 -d | tee {$customSshKeyLocation} > /dev/null")
                : "echo '{$privateKey}' | base64 -d | tee {$customSshKeyLocation} > /dev/null",
            'hidden' => true,
            'skip_command_log' => true,
        ]);
        $commands->push($this->gitCommand($execInDocker ? executeInDocker($deploymentUuid, "chmod 600 {$customSshKeyLocation}") : "chmod 600 {$customSshKeyLocation}"));

        return $commands;
    }

    /**
     * gitSshSetupCommand() and ' && ' for git commands that run on the server, not in a helper container.
     * The files are removed when the script exits. Git over HTTP(S) gets no setup: for a non-root SSH user
     * the setup makes the sudo parser run the whole line with bash, which the server may not have.
     */
    private function serverGitSshSetupPrefix(string $uuid): string
    {
        if (! $this->gitUsesSsh()) {
            return '';
        }

        return "trap 'rm -f ".gitSshConfigFile($uuid).' '.gitKnownHostsFile($uuid)."' EXIT && ".gitSshSetupCommand($uuid, $this->git_ssh_known_hosts, onServer: true).' && ';
    }

    /**
     * Whether git can reach the repository over SSH. Only an http(s) URL without a deploy key, a GitHub App,
     * and a connected GitLab or Gitea source (which clone with a token over HTTPS) never use SSH.
     */
    private function gitUsesSsh(): bool
    {
        $deploymentType = $this->deploymentType();
        if ($deploymentType === 'deploy_key') {
            return true;
        }
        if ($deploymentType === 'source') {
            if ($this->source instanceof GithubApp) {
                return false;
            }
            if (($this->source instanceof GitlabApp || $this->source instanceof GiteaApp) && $this->source->isConnected()) {
                return false;
            }
        }

        return preg_match('#\Ahttps?://#i', (string) $this->git_repository) !== 1;
    }

    /**
     * The COOLIFY_BRANCH value of a deployment. Preview deployments use the pull request ref.
     */
    public function coolifyBranch(int $pullRequestId = 0): ?string
    {
        if ($pullRequestId !== 0) {
            return "pull/{$pullRequestId}/head";
        }

        return $this->git_branch;
    }

    /**
     * @param  bool  $untrusted_source  The pull request comes from a fork (or Coolify does not know where its branch is). Its
     *                                  content then gets the credential only for the repository of the application: an HTTPS
     *                                  credential is sent only to the repository path, and an SSH key is used only to fetch.
     */
    public function generateGitImportCommands(string $deployment_uuid, int $pull_request_id = 0, ?string $git_type = null, bool $exec_in_docker = true, bool $only_checkout = false, ?string $custom_base_dir = null, ?string $commit = null, bool $untrusted_source = false)
    {
        $this->ensureGitSourceExists();
        $commit = $commit ?: ($this->git_commit_sha ?: 'HEAD');
        $branch = $this->git_branch;
        ['repository' => $customRepository, 'port' => $customPort] = $this->customRepository();
        $baseDir = $custom_base_dir ?? $this->generateBaseDir($deployment_uuid);
        $customSshKeyLocation = "/root/.ssh/id_rsa_coolify_{$deployment_uuid}";
        $untrustedSshCommand = $untrusted_source ? $this->gitSshCommandWithoutKey($deployment_uuid) : null;

        // Escape shell arguments for safety to prevent command injection
        $escapedBranch = escapeshellarg($branch);
        $escapedBaseDir = escapeshellarg($baseDir);

        $commands = collect([]);

        // Check if shallow clone is enabled
        $isShallowCloneEnabled = $this->settings?->is_git_shallow_clone_enabled ?? false;
        $depthFlag = $isShallowCloneEnabled ? ' --depth=1' : '';

        $submoduleFlags = '';
        // An untrusted source fetches its submodules after the checkout of its own commit.
        if ($this->settings->is_git_submodules_enabled && ! $untrusted_source) {
            $submoduleFlags = ' --recurse-submodules';
            if ($isShallowCloneEnabled) {
                $submoduleFlags .= ' --shallow-submodules';
            }
        }

        // `--` ends the options, so a repository value that starts with `-` is not read as a git option.
        $git_clone_command = "git clone{$depthFlag}{$submoduleFlags} -b {$escapedBranch} --";
        if ($only_checkout) {
            $git_clone_command = "git clone{$depthFlag}{$submoduleFlags} --no-checkout -b {$escapedBranch} --";
        }
        if ($pull_request_id !== 0) {
            $pr_branch_name = "pr-{$pull_request_id}-coolify";
            // A deployment of a specific pull request commit (for example an approved fork commit) stays on that commit
            // when the pull request gets new commits before the clone.
            $pr_checkout_target = $commit !== 'HEAD' ? $commit : $pr_branch_name;
        }
        if ($this->deploymentType() === 'source') {
            $source_html_url = data_get($this, 'source.html_url');
            $url = parse_url(filter_var($source_html_url, FILTER_SANITIZE_URL));
            $source_html_url_host = $url['host'];
            $source_html_url_scheme = $url['scheme'];

            if ($this->source->getMorphClass() === GithubApp::class) {
                if ($this->source->is_public) {
                    $fullRepoUrl = "{$this->source->html_url}/{$customRepository}";
                    $escapedRepoUrl = escapeshellarg("{$this->source->html_url}/{$customRepository}");
                    $git_clone_command = "{$git_clone_command} {$escapedRepoUrl} {$escapedBaseDir}";
                    $git_clone_command = $this->setGitImportSettings($deployment_uuid, $git_clone_command, public: true, commit: $commit, baseDir: $baseDir, onlyCheckout: $only_checkout, untrustedSshCommand: $untrustedSshCommand);
                    if ($exec_in_docker) {
                        $commands->push($this->gitCommand(executeInDocker($deployment_uuid, $git_clone_command)));
                    } else {
                        $commands->push($this->gitCommand($git_clone_command));
                    }
                } else {
                    $github_access_token = generateGithubCloneToken($this->source);
                    $encodedToken = rawurlencode($github_access_token);

                    $untrustedCloneUrl = "{$source_html_url_scheme}://{$source_html_url_host}/{$customRepository}.git";
                    $gitConfigOption = $untrusted_source
                        ? $this->gitRepositoryCredentialOptions($untrustedCloneUrl, 'x-access-token', $github_access_token)
                        : $this->gitTokenUrlRewriteOptions(
                            tokenBaseUrl: "{$source_html_url_scheme}://x-access-token:{$encodedToken}@{$source_html_url_host}/",
                            httpsBaseUrl: "{$source_html_url_scheme}://{$source_html_url_host}/",
                            sshHost: $source_html_url_host,
                            sshUser: $this->source->custom_user,
                        );
                    $git_clone_command = str_replace('git clone', "git {$gitConfigOption} clone", $git_clone_command);

                    $fullRepoUrl = "$source_html_url_scheme://x-access-token:$encodedToken@$source_html_url_host/{$customRepository}".($exec_in_docker ? '.git' : '');
                    // The origin URL of an untrusted clone has no token, so relative submodule URLs do not get it.
                    // fullRepoUrl keeps it: the deployment uses it only for ls-remote of the repository itself.
                    $escapedRepoUrl = escapeshellarg($untrusted_source ? $untrustedCloneUrl : $fullRepoUrl);
                    $git_clone_command = "{$git_clone_command} {$escapedRepoUrl} {$escapedBaseDir}";
                    $git_clone_command = $this->setGitImportSettings($deployment_uuid, $git_clone_command, public: false, commit: $commit, gitConfigOptions: $gitConfigOption, baseDir: $baseDir, onlyCheckout: $only_checkout, untrustedSshCommand: $untrustedSshCommand);
                    if ($exec_in_docker) {
                        $commands->push($this->gitCommand(executeInDocker($deployment_uuid, $git_clone_command)));
                    } else {
                        $commands->push($this->gitCommand($git_clone_command));
                    }
                }
                if ($pull_request_id !== 0) {
                    $branch = "pull/{$pull_request_id}/head:$pr_branch_name";

                    $git_checkout_command = $this->buildGitCheckoutCommand($pr_checkout_target, gitSshCommand($deployment_uuid), $gitConfigOption ?? null, untrustedSshCommand: $untrustedSshCommand);
                    $escapedPrBranch = escapeshellarg($branch);
                    // The origin URL of an untrusted clone has no token, so its fetch needs the credential options.
                    $gitFetch = $untrusted_source && isset($gitConfigOption) ? "git {$gitConfigOption} fetch" : 'git fetch';
                    $git_pr_command = "{$this->gitLfsSkipSmudgePrefix($only_checkout)}cd {$escapedBaseDir} && {$gitFetch} origin {$escapedPrBranch} && $git_checkout_command";
                    if ($exec_in_docker) {
                        $commands->push($this->gitCommand(executeInDocker($deployment_uuid, $git_pr_command)));
                    } else {
                        $commands->push($this->gitCommand($git_pr_command));
                    }
                }

                return [
                    'commands' => $this->gitCommandsAsShellCommand($commands),
                    'branch' => $branch,
                    'fullRepoUrl' => $fullRepoUrl,
                    'git' => 'git'.(isset($gitConfigOption) ? " {$gitConfigOption}" : ''),
                ];
            }

            if (in_array($this->source->getMorphClass(), [GitlabApp::class, GiteaApp::class], true)) {
                $oauthSource = $this->source;
                $isGiteaSource = $oauthSource instanceof GiteaApp;
                $pullRequestRef = $isGiteaSource ? "pull/{$pull_request_id}/head" : "merge-requests/{$pull_request_id}/head";

                if ($oauthSource->isConnected()) {
                    $token = $isGiteaSource ? generateGiteaCloneToken($oauthSource) : generateGitlabCloneToken($oauthSource);
                    $encodedToken = rawurlencode($token);
                    $pathPrefix = rtrim($url['path'] ?? '', '/');
                    $source_html_url_host = $this->urlHostWithPort($url ?: []);

                    $untrustedCloneUrl = "{$source_html_url_scheme}://{$source_html_url_host}{$pathPrefix}/{$customRepository}.git";
                    $gitConfigOption = $untrusted_source
                        ? $this->gitRepositoryCredentialOptions($untrustedCloneUrl, 'oauth2', $token)
                        : $this->gitTokenUrlRewriteOptions(
                            tokenBaseUrl: "{$source_html_url_scheme}://oauth2:{$encodedToken}@{$source_html_url_host}{$pathPrefix}/",
                            httpsBaseUrl: "{$source_html_url_scheme}://{$source_html_url_host}{$pathPrefix}/",
                            sshHost: $url['host'] ?? '',
                            sshUser: $oauthSource->custom_user,
                        );
                    $git_clone_command = str_replace('git clone', "git {$gitConfigOption} clone", $git_clone_command);

                    $repoUrl = "{$source_html_url_scheme}://oauth2:{$encodedToken}@{$source_html_url_host}{$pathPrefix}/{$customRepository}.git";
                    $fullRepoUrl = $repoUrl;
                    // The origin URL of an untrusted clone has no token, so relative submodule URLs do not get it.
                    $escapedRepoUrl = escapeshellarg($untrusted_source ? $untrustedCloneUrl : $repoUrl);
                    $git_clone_command_base = "{$git_clone_command} {$escapedRepoUrl} {$escapedBaseDir}";
                    $git_clone_command = $this->setGitImportSettings($deployment_uuid, $git_clone_command_base, commit: $commit, gitConfigOptions: $gitConfigOption, baseDir: $baseDir, onlyCheckout: $only_checkout, untrustedSshCommand: $untrustedSshCommand);

                    if ($pull_request_id !== 0) {
                        $branch = "{$pullRequestRef}:{$pr_branch_name}";
                        if ($exec_in_docker) {
                            $commands->push(executeInDocker($deployment_uuid, "echo 'Checking out {$branch}'"));
                        } else {
                            $commands->push("echo 'Checking out {$branch}'");
                        }
                        $git_checkout_command = $this->buildGitCheckoutCommand($pr_checkout_target, gitSshCommand($deployment_uuid), $gitConfigOption, untrustedSshCommand: $untrustedSshCommand);
                        $escapedPrBranch = escapeshellarg($branch);
                        $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && git {$gitConfigOption} fetch origin {$escapedPrBranch} && {$git_checkout_command}";
                    }

                    if ($exec_in_docker) {
                        $commands->push(executeInDocker($deployment_uuid, $git_clone_command));
                    } else {
                        $commands->push($git_clone_command);
                    }

                    return [
                        'commands' => $commands->implode(' && '),
                        'branch' => $branch,
                        'fullRepoUrl' => $fullRepoUrl,
                        'git' => "git {$gitConfigOption}",
                    ];
                }

                $private_key = ($isGiteaSource ? giteaAppPrivateKey($oauthSource) : gitlabAppPrivateKey($oauthSource))?->private_key;

                if ($private_key) {
                    $fullRepoUrl = $customRepository;
                    $private_key = base64_encode($private_key);
                    $gitlabPort = $oauthSource->custom_port ?? 22;
                    $escapedCustomRepository = escapeshellarg($customRepository);
                    $gitlabSshCommand = gitSshCommand($deployment_uuid, $gitlabPort, $customSshKeyLocation);
                    $gitlabGitSshCommand = "GIT_SSH_COMMAND=\"{$gitlabSshCommand}\"";
                    $git_clone_command_base = "{$gitlabGitSshCommand} {$git_clone_command} {$escapedCustomRepository} {$escapedBaseDir}";
                    $git_clone_command = $this->setGitImportSettings($deployment_uuid, $git_clone_command_base, commit: $commit, gitSshCommand: $gitlabSshCommand, baseDir: $baseDir, onlyCheckout: $only_checkout, untrustedSshCommand: $untrustedSshCommand);
                    $commands = $this->gitSshKeySetupCommands($deployment_uuid, $private_key, $exec_in_docker);

                    if ($pull_request_id !== 0) {
                        $branch = "{$pullRequestRef}:$pr_branch_name";
                        if ($exec_in_docker) {
                            $commands->push($this->gitCommand(executeInDocker($deployment_uuid, "echo 'Checking out $branch'")));
                        } else {
                            $commands->push($this->gitCommand("echo 'Checking out $branch'"));
                        }
                        $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && {$gitlabGitSshCommand} git fetch origin $branch && ".$this->buildGitCheckoutCommand($pr_checkout_target, $gitlabSshCommand, untrustedSshCommand: $untrustedSshCommand);
                    }

                    if ($exec_in_docker) {
                        $commands->push($this->gitCommand(executeInDocker($deployment_uuid, $git_clone_command)));
                    } else {
                        $commands->push($this->gitCommand($git_clone_command));
                    }

                    return [
                        'commands' => $commands,
                        'branch' => $branch,
                        'fullRepoUrl' => $fullRepoUrl,
                        'git' => "{$gitlabGitSshCommand} git",
                    ];
                }

                $fullRepoUrl = $customRepository;
                $escapedCustomRepository = escapeshellarg($customRepository);
                $git_clone_command = "{$git_clone_command} {$escapedCustomRepository} {$escapedBaseDir}";
                $git_clone_command = $this->setGitImportSettings($deployment_uuid, $git_clone_command, public: true, commit: $commit, baseDir: $baseDir, onlyCheckout: $only_checkout, untrustedSshCommand: $untrustedSshCommand);

                if ($exec_in_docker) {
                    $commands->push($this->gitCommand(executeInDocker($deployment_uuid, $git_clone_command)));
                } else {
                    $commands->push($this->gitCommand($git_clone_command));
                }

                return [
                    'commands' => $this->gitCommandsAsShellCommand($commands),
                    'branch' => $branch,
                    'fullRepoUrl' => $fullRepoUrl,
                    'git' => 'git',
                ];
            }
        }
        if ($this->deploymentType() === 'deploy_key') {
            $fullRepoUrl = $customRepository;
            $private_key = data_get($this, 'private_key.private_key');
            if (is_null($private_key)) {
                throw new RuntimeException('Private key not found. Please add a private key to the application and try again.');
            }
            $private_key = base64_encode($private_key);
            $escapedCustomRepository = escapeshellarg($customRepository);
            $deployKeySshCommand = gitSshCommand($deployment_uuid, $customPort, $customSshKeyLocation);
            $deployKeyGitSshCommand = "GIT_SSH_COMMAND=\"{$deployKeySshCommand}\"";
            $git_clone_command_base = "{$deployKeyGitSshCommand} {$git_clone_command} {$escapedCustomRepository} {$escapedBaseDir}";
            $git_clone_command = $this->setGitImportSettings($deployment_uuid, $git_clone_command_base, commit: $commit, gitSshCommand: $deployKeySshCommand, baseDir: $baseDir, onlyCheckout: $only_checkout, untrustedSshCommand: $untrustedSshCommand);
            $commands = $this->gitSshKeySetupCommands($deployment_uuid, $private_key, $exec_in_docker);
            if ($pull_request_id !== 0) {
                if ($git_type === 'gitlab') {
                    $branch = "merge-requests/{$pull_request_id}/head:$pr_branch_name";
                    if ($exec_in_docker) {
                        $commands->push($this->gitCommand(executeInDocker($deployment_uuid, "echo 'Checking out $branch'")));
                    } else {
                        $commands->push($this->gitCommand("echo 'Checking out $branch'"));
                    }
                    $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && {$deployKeyGitSshCommand} git fetch origin $branch && ".$this->buildGitCheckoutCommand($pr_checkout_target, $deployKeySshCommand, untrustedSshCommand: $untrustedSshCommand);
                } elseif ($git_type === 'github' || $git_type === 'gitea') {
                    $branch = "pull/{$pull_request_id}/head:$pr_branch_name";
                    if ($exec_in_docker) {
                        $commands->push($this->gitCommand(executeInDocker($deployment_uuid, "echo 'Checking out $branch'")));
                    } else {
                        $commands->push($this->gitCommand("echo 'Checking out $branch'"));
                    }
                    $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && {$deployKeyGitSshCommand} git fetch origin $branch && ".$this->buildGitCheckoutCommand($pr_checkout_target, $deployKeySshCommand, untrustedSshCommand: $untrustedSshCommand);
                } elseif ($git_type === 'bitbucket') {
                    if ($exec_in_docker) {
                        $commands->push($this->gitCommand(executeInDocker($deployment_uuid, "echo 'Checking out $branch'")));
                    } else {
                        $commands->push($this->gitCommand("echo 'Checking out $branch'"));
                    }
                    $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && {$deployKeyGitSshCommand} ".$this->buildGitCheckoutCommand($commit, $deployKeySshCommand, untrustedSshCommand: $untrustedSshCommand);
                }
            }

            if ($exec_in_docker) {
                $commands->push($this->gitCommand(executeInDocker($deployment_uuid, $git_clone_command)));
            } else {
                $commands->push($this->gitCommand($git_clone_command));
            }

            return [
                'commands' => $commands,
                'branch' => $branch,
                'fullRepoUrl' => $fullRepoUrl,
                'git' => "{$deployKeyGitSshCommand} git",
            ];
        }
        if ($this->deploymentType() === 'other') {
            $fullRepoUrl = $customRepository;
            $escapedCustomRepository = escapeshellarg($customRepository);
            $gitConfigOption = $this->gitHttpsCredentialConfigOption();
            if ($untrusted_source && preg_match('#\Ahttps?://#i', $customRepository) === 1) {
                // The credential moves out of the URL, which git saves as origin, to a header for the repository only.
                $url = parse_url($customRepository) ?: [];
                [$username, $password] = $this->usesGitHttpsCredential()
                    ? [$this->git_https_username ?? '', $this->git_https_password]
                    : [$url['user'] ?? '', $url['pass'] ?? ''];
                $cloneUrl = (string) Url::fromString($customRepository)->withUserInfo('');
                $escapedCustomRepository = escapeshellarg($cloneUrl);
                $gitConfigOption = filled($username) || filled($password) ? $this->gitRepositoryCredentialOptions($cloneUrl, $username, $password) : null;
            }
            $gitCommand = $gitConfigOption ? "git {$gitConfigOption}" : 'git';
            $otherSshCommand = gitSshCommand($deployment_uuid, $customPort, '/root/.ssh/id_rsa', identitiesOnly: false);
            // The clone checks the host key like the ls-remote before it. It also fetches the submodules, and a port here
            // would replace their ports, so it is set only when customRepository() removed it from the address.
            $clonePort = $customRepository === $this->git_repository ? null : $customPort;
            $cloneSshCommand = gitSshCommand($deployment_uuid, $clonePort, '/root/.ssh/id_rsa', identitiesOnly: false);
            $cloneCommand = $this->gitUsesSsh() ? "GIT_SSH_COMMAND=\"{$cloneSshCommand}\" {$gitCommand}" : $gitCommand;
            $git_clone_command = str_replace('git clone', "{$cloneCommand} clone", $git_clone_command);
            $git_clone_command = "{$git_clone_command} {$escapedCustomRepository} {$escapedBaseDir}";
            $git_clone_command = $this->setGitImportSettings($deployment_uuid, $git_clone_command, public: true, commit: $commit, gitConfigOptions: $gitConfigOption, baseDir: $baseDir, onlyCheckout: $only_checkout, untrustedSshCommand: $untrustedSshCommand);

            if ($pull_request_id !== 0) {
                if ($git_type === 'gitlab') {
                    $branch = "merge-requests/{$pull_request_id}/head:$pr_branch_name";
                    if ($exec_in_docker) {
                        $commands->push($this->gitCommand(executeInDocker($deployment_uuid, "echo 'Checking out $branch'")));
                    } else {
                        $commands->push($this->gitCommand("echo 'Checking out $branch'"));
                    }
                    $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && GIT_SSH_COMMAND=\"{$otherSshCommand}\" {$gitCommand} fetch origin $branch && ".$this->buildGitCheckoutCommand($pr_checkout_target, $otherSshCommand, $gitConfigOption, untrustedSshCommand: $untrustedSshCommand);
                } elseif ($git_type === 'github' || $git_type === 'gitea') {
                    $branch = "pull/{$pull_request_id}/head:$pr_branch_name";
                    if ($exec_in_docker) {
                        $commands->push($this->gitCommand(executeInDocker($deployment_uuid, "echo 'Checking out $branch'")));
                    } else {
                        $commands->push($this->gitCommand("echo 'Checking out $branch'"));
                    }
                    $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && GIT_SSH_COMMAND=\"{$otherSshCommand}\" {$gitCommand} fetch origin $branch && ".$this->buildGitCheckoutCommand($pr_checkout_target, $otherSshCommand, $gitConfigOption, untrustedSshCommand: $untrustedSshCommand);
                } elseif ($git_type === 'bitbucket') {
                    if ($exec_in_docker) {
                        $commands->push($this->gitCommand(executeInDocker($deployment_uuid, "echo 'Checking out $branch'")));
                    } else {
                        $commands->push($this->gitCommand("echo 'Checking out $branch'"));
                    }
                    $git_clone_command = "{$git_clone_command} && cd {$escapedBaseDir} && GIT_SSH_COMMAND=\"{$otherSshCommand}\" ".$this->buildGitCheckoutCommand($commit, $otherSshCommand, $gitConfigOption, untrustedSshCommand: $untrustedSshCommand);
                }
            }

            if ($exec_in_docker) {
                $commands->push($this->gitCommand(executeInDocker($deployment_uuid, $git_clone_command)));
            } else {
                $commands->push($this->gitCommand($git_clone_command));
            }

            return [
                'commands' => $this->gitCommandsAsShellCommand($commands),
                'branch' => $branch,
                'fullRepoUrl' => $fullRepoUrl,
                'git' => $cloneCommand,
            ];
        }
    }

    public function oldRawParser()
    {
        try {
            $yaml = parseDockerComposeYaml($this->docker_compose_raw);
        } catch (\Exception $e) {
            throw new RuntimeException($e->getMessage());
        }
        $services = data_get($yaml, 'services');

        $commands = collect([]);
        $services = collect($services)->map(function ($service) use ($commands) {
            $serviceVolumes = collect(data_get($service, 'volumes', []));
            if ($serviceVolumes->count() > 0) {
                foreach ($serviceVolumes as $volume) {
                    $workdir = $this->workdir();
                    $type = null;
                    $source = null;
                    if (is_string($volume)) {
                        $source = parseDockerVolumeString($volume)['source'];
                        if (sourceIsLocal($source)) {
                            $type = str('bind');
                        }
                    } elseif (is_array($volume)) {
                        $type = data_get_str($volume, 'type');
                        $source = data_get_str($volume, 'source');
                    }
                    if ($type?->value() === 'bind') {
                        $source = str($source);
                        if ($source->value() === '/var/run/docker.sock') {
                            continue;
                        }
                        if ($source->value() === '/tmp' || $source->value() === '/tmp/') {
                            continue;
                        }
                        if ($source->startsWith('.')) {
                            $source = replaceLocalSource($source, str($workdir));
                        }
                        $mkdirCommand = rawComposeBindMkdirCommand($source->value());
                        if ($mkdirCommand !== null) {
                            $commands->push($mkdirCommand);
                        }
                    }
                }
            }
            data_set($service, 'labels', $this->withRawComposeManagementLabels((array) (data_get($service, 'labels') ?? [])));

            return $service;
        });
        data_set($yaml, 'services', $services->toArray());
        $this->docker_compose_raw = Yaml::dump($yaml, 10, 2);

        instant_remote_process($commands, $this->destination->server, false);
    }

    /**
     * Adds the Coolify management labels to the labels of a raw Compose service. Compose accepts a
     * `key: value` map or a `key=value` list, and the result keeps the form of the input.
     *
     * @param  array<int|string, mixed>  $labels
     * @return array<int|string, mixed>
     */
    private function withRawComposeManagementLabels(array $labels): array
    {
        $managementLabels = [
            'coolify.managed' => 'true',
            'coolify.applicationUuid' => $this->uuid,
            'coolify.type' => 'application',
        ];

        if (! array_is_list($labels)) {
            return array_merge($labels, $managementLabels);
        }

        $userLabels = array_filter($labels, fn ($label) => ! is_string($label)
            || ! array_key_exists(str($label)->before('=')->trim()->value(), $managementLabels));
        $addedLabels = collect($managementLabels)->map(fn ($value, $key) => "{$key}={$value}")->values()->all();

        return [...array_values($userLabels), ...$addedLabels];
    }

    /**
     * The services of the Compose file, read without parse(). A parse saves volumes and variables, so
     * code that only needs the service names uses this.
     *
     * @return array<string, mixed>
     */
    public function composeServicesWithoutParse(): array
    {
        try {
            $services = data_get(parseDockerComposeYaml((string) $this->docker_compose_raw), 'services');
        } catch (\Throwable) {
            return [];
        }

        return is_array($services) ? $services : [];
    }

    /**
     * The image that a security update set for a Compose service, while the compose file still names the image it
     * replaced. When the user changes that image in the compose file (in Git), the compose file wins again.
     */
    public function composeImageOverride(string $serviceName, ?string $composeImage): ?string
    {
        $override = data_get($this->docker_compose_image_overrides, $serviceName);
        if (! is_array($override) || ! is_string($override['from'] ?? null) || ! is_string($override['to'] ?? null)) {
            return null;
        }

        return $composeImage !== null && trim($composeImage) === trim($override['from']) ? $override['to'] : null;
    }

    /**
     * The overrides that still apply to the compose file, keyed by the service name.
     *
     * @return array<string, array{from: string, to: string}>
     */
    public function activeComposeImageOverrides(): array
    {
        try {
            $services = data_get(parseDockerComposeYaml((string) $this->docker_compose_raw), 'services', []);
        } catch (\Throwable) {
            return [];
        }

        $active = [];
        foreach ((array) $this->docker_compose_image_overrides as $serviceName => $override) {
            $image = is_array($services) ? ($services[$serviceName]['image'] ?? null) : null;
            if ($this->composeImageOverride((string) $serviceName, is_string($image) ? $image : null) !== null) {
                $active[(string) $serviceName] = ['from' => (string) $override['from'], 'to' => (string) $override['to']];
            }
        }

        return $active;
    }

    /**
     * Removes the overrides whose image the compose file no longer names, so a later compose file that names that
     * image again does not turn them on. Keeps them all when the compose file cannot be read.
     */
    public function forgetStaleComposeImageOverrides(): void
    {
        $stored = (array) $this->docker_compose_image_overrides;
        if ($stored === []) {
            return;
        }

        try {
            $services = data_get(parseDockerComposeYaml((string) $this->docker_compose_raw), 'services');
        } catch (\Throwable) {
            return;
        }
        if (! is_array($services)) {
            return;
        }

        $active = $this->activeComposeImageOverrides();
        if (count($active) === count($stored)) {
            return;
        }

        $value = $active === [] ? null : $active;
        static::query()->whereKey($this->getKey())->update(['docker_compose_image_overrides' => $value === null ? null : json_encode($value)]);
        $this->docker_compose_image_overrides = $value;
        $this->syncOriginalAttribute('docker_compose_image_overrides');
    }

    /**
     * Whether a preview renames its Compose services to "<name>-pr-<id>". The legacy parser (version 1 and 2)
     * always does. On the predefined network and on a Compose network with a fixed name (`name:` or
     * `external:`), the services of the preview and of production share one network, where Docker Compose
     * gives each container its service name as a hostname: without the rename, a preview service would
     * also answer for the production service.
     */
    public function renamesPreviewComposeServices(): bool
    {
        if ((int) $this->compose_parsing_version < 3 || (bool) data_get($this, 'settings.connect_to_docker_network')) {
            return true;
        }

        try {
            $networks = data_get(parseDockerComposeYaml((string) $this->docker_compose_raw), 'networks', []);
        } catch (\Throwable) {
            return false;
        }

        return collect(is_array($networks) ? $networks : [])
            ->contains(fn ($network) => filled(data_get($network, 'name')) || (bool) data_get($network, 'external'));
    }

    /**
     * Warnings for a preview that shares a network with production: an environment value that uses the
     * name of a Compose service as a hostname (`db`, `db:5432`, `postgres://user@db/app`) can reach the
     * container of production on that network.
     *
     * @return list<string>
     */
    public function previewSharedNetworkHostnameWarnings(): array
    {
        if ((int) $this->compose_parsing_version < 3 || ! $this->renamesPreviewComposeServices()) {
            return [];
        }
        try {
            $services = data_get(parseDockerComposeYaml((string) $this->docker_compose_raw), 'services', []);
        } catch (\Throwable) {
            return [];
        }
        if (! is_array($services) || $services === []) {
            return [];
        }

        $values = collect($this->environment_variables_preview()->get())
            ->mapWithKeys(fn (EnvironmentVariable $variable): array => [$variable->key => (string) $variable->value]);
        foreach ($services as $service) {
            $environment = data_get($service, 'environment', []);
            foreach (is_array($environment) ? $environment : [] as $key => $value) {
                if (is_int($key) && is_string($value) && str_contains($value, '=')) {
                    [$key, $value] = explode('=', $value, 2);
                }
                if (is_string($key) && is_scalar($value)) {
                    $values->put($key, (string) $value);
                }
            }
        }

        $warnings = [];
        foreach ($values as $key => $value) {
            foreach (array_keys($services) as $serviceName) {
                $name = preg_quote((string) $serviceName, '/');
                // The whole value (`db`, `db:5432`), or the host of a URL (`http://db/`, `postgres://user@db:5432/app`).
                if (preg_match('/^'.$name.'(:\d+)?$|(\/\/|@)'.$name.'(?=[:\/?]|$)/', $value) !== 1) {
                    continue;
                }
                $variable = 'SERVICE_NAME_'.str((string) $serviceName)->replace('-', '_')->replace('.', '_')->upper();
                $warnings[] = "This preview shares a network with production. The variable {$key} uses the service name \"{$serviceName}\" as a hostname, which can reach the production container. Use \${{$variable}} as the hostname instead.";
            }
        }

        return $warnings;
    }

    public function parse(int $pull_request_id = 0, ?int $preview_id = null, ?string $commit = null)
    {
        if ((int) $this->compose_parsing_version >= 3) {
            return applicationParser($this, $pull_request_id, $preview_id, $commit);
        } elseif ($this->docker_compose_raw) {
            return parseDockerComposeFile(resource: $this, isNew: false, pull_request_id: $pull_request_id, preview_id: $preview_id);
        } else {
            return collect([]);
        }
    }

    /**
     * Logs a failed git command on the server and returns its last error line for the user, or a hint
     * to review the SSH host key when the host key check failed.
     * Credentials in URLs (such as GitHub App or GitLab tokens) are removed from both, and the
     * line is HTML-escaped because error toasts render HTML.
     */
    private function gitFailureReason(string $summary, string $errorOutput): string
    {
        $errorOutput = (string) preg_replace('~([a-z][a-z0-9+.-]*://)[^/\s@\'"]+@~i', '$1***@', trim($errorOutput));
        Log::warning($summary, [
            'application_uuid' => $this->uuid,
            'server_uuid' => $this->destination?->server?->uuid,
            'error' => $errorOutput,
        ]);

        if (str_contains($errorOutput, 'you have requested strict checking')) {
            return '<br><br>Reason: '.e('No SSH host key is saved for this Git host, and the SSH client on the server (OpenSSH older than 7.6) cannot trust a new host key on first use. Open Source > SSH host keys and use Fetch current host key. Compare the fingerprint with the Git host administrator before you accept it.');
        }
        if (str_contains($errorOutput, 'Host key verification failed')) {
            return '<br><br>Reason: '.e('The Git host sent an SSH host key that is not the saved or published key. Open Source > SSH host keys and use Fetch current host key. Compare the fingerprint with the Git host administrator before you accept it.');
        }

        $lines = collect(explode("\n", $errorOutput))->map(fn (string $line) => trim($line))->filter()->values();
        // Git and SSH print progress, known-hosts and multiplexing notes, and a generic access hint around the real cause.
        $reasonLines = $lines->reject(fn (string $line) => Str::startsWith($line, [
            'Cloning into',
            'Warning: Permanently added',
            'Control socket connect(',
            'ControlSocket ',
            'mux_client_',
            'Please make sure you have the correct access rights',
            'and the repository exists.',
        ]))->take(-10);
        if ($reasonLines->isEmpty()) {
            $reasonLines = $lines->take(-1);
        }

        $hint = '';
        // Git prints these when the TCP connection to the Git host drops during the download.
        if (Str::contains($errorOutput, ['RPC failed', 'early EOF', 'unexpected disconnect while reading sideband packet'])) {
            $hint = 'The connection to the Git host broke while the server downloaded the repository. This is a network problem between the server and the Git host (for example a firewall, proxy, NAT, MTU, or a timeout of the Git host). Try again.';
            if (! $this->settings?->is_git_shallow_clone_enabled) {
                $hint .= ' For a large repository, set Clone depth to Shallow clone on the Advanced page of the application.';
            }
            $hint = '<br><br>'.e($hint);
        }

        return $reasonLines->isEmpty() ? $hint : $hint.'<br><br>Reason: '.$reasonLines->map(fn (string $line) => e(str($line)->limit(300)->value()))->implode('<br>');
    }

    /**
     * One shell command that clones the repository without a checkout into $checkoutDir on the server,
     * with the same credentials (GitHub App token, GitLab token, or deploy key) as a deployment.
     */
    public function serverCheckoutCommand(string $uuid, string $checkoutDir, ?string $commit = null): string
    {
        return $this->serverCheckout($uuid, $checkoutDir, commit: $commit)['command'];
    }

    /**
     * Clones the repository without a checkout into $checkoutDir on the server, with the same credentials
     * (GitHub App token, GitLab token, or deploy key) as a deployment. Returns the clone command, and the
     * git command with the same credentials for later steps in the same script.
     *
     * A clone without file contents (`$withoutFileContents`) downloads only the commit and its trees. Git
     * downloads the content of a file when a later step reads it, so that step must use the returned git
     * command and run before the script exits (the script removes a deploy key when it exits).
     *
     * @return array{command: string, git: string}
     */
    public function serverCheckout(string $uuid, string $checkoutDir, bool $withoutFileContents = false, ?string $commit = null): array
    {
        ['commands' => $cloneCommand, 'git' => $git] = $this->generateGitImportCommands(deployment_uuid: $uuid, only_checkout: true, exec_in_docker: false, custom_base_dir: $checkoutDir, commit: $commit);
        $cloneOptions = $withoutFileContents ? ' clone --quiet --filter=blob:none ' : ' clone --quiet ';

        // Callers read data from stdout after the checkout, so progress lines of the checkout go to stderr.
        return [
            'command' => 'exec >&2 && '.$this->serverGitSshSetupPrefix($uuid).str_replace(' clone ', $cloneOptions, $this->gitCommandsAsShellCommand($cloneCommand)),
            'git' => $git,
        ];
    }

    /**
     * Commands that clone the repository on the server and print the Compose file. They run on the
     * server itself, not in a helper container, so the clone uses an absolute folder in /tmp.
     *
     * The clone has no file contents, and git downloads only the Compose file when the read needs it. So the
     * read runs in the script of the clone, with the git command that has the credentials of the clone (a deploy
     * key exists only until that script exits). The clone writes to stderr, so fd 3 keeps stdout for the file.
     *
     * The file is read from the Git objects, not from a working tree, so no checkout is needed. Only
     * regular files are loaded; a symbolic link (mode 120000) gets a clear error message.
     *
     * @return Collection<int, string>
     */
    private function composeFileReadCommands(string $uuid): Collection
    {
        $checkoutDir = "/tmp/{$uuid}/checkout";
        ['script' => $checkoutScript, 'git' => $git, 'composeFile' => $composeFile, 'inSubmodule' => $inSubmodule] = $this->composeFileCheckoutScript($uuid, withoutFileContents: true);
        // Go into the submodule that contains the Compose file, and read the file from the objects of that submodule.
        $enterSubmodule = $inSubmodule ? ComposeIncludeFlattener::enterSubmoduleScript() : '';
        $readComposeFile = implode(' ', [
            'file='.escapeshellarg($composeFile).';',
            $enterSubmodule,
            'git ls-tree HEAD -- "$file" | {',
            'read -r mode type object path;',
            'case "$mode" in',
            '100644|100755) ;;',
            "120000) echo 'The Docker Compose file is a symbolic link.' >&2; exit 1 ;;",
            "*) echo 'No such file' >&2; exit 1 ;;",
            'esac;',
            'if [ "$('.$git.' cat-file -s "$object" </dev/null)" -gt '.self::MAX_DOCKER_COMPOSE_SIZE_BYTES." ]; then echo '__COOLIFY_COMPOSE_TOO_LARGE__';",
            'else '.$git.' cat-file blob "$object" </dev/null; fi;',
            '}',
        ]);

        return collect([
            // No `-p` and no `rm -rf` first: mkdir fails when the folder exists, so another user of the server
            // cannot plant the folder or a symbolic link at the path before the clone. Mode 700 keeps the clone
            // private to root. The sudo parser runs mkdir as root, so each `cd` into the folder is inside a
            // `sh -c` script that also runs as root.
            "mkdir -m 700 /tmp/{$uuid}",
            // One sh -c line: the non-root sudo parser would turn `&& if ...; then` into invalid `&& sudo if`.
            'sh -c '.escapeshellarg("cd /tmp/{$uuid} || exit 1; exec 3>&1; {$checkoutScript} && cd {$checkoutDir} && exec >&3 3>&- && { {$readComposeFile}; }"),
        ]);
    }

    /**
     * Replaces the clone of composeFileReadCommands() with a clone that has all file contents. The include
     * resolution reads files in later commands, after the credentials of the first clone are removed.
     */
    private function composeFileFullCheckoutCommand(string $uuid): string
    {
        ['script' => $checkoutScript] = $this->composeFileCheckoutScript($uuid, withoutFileContents: false);

        return 'sh -c '.escapeshellarg("cd /tmp/{$uuid} || exit 1; rm -rf /tmp/{$uuid}/checkout && {$checkoutScript}");
    }

    /**
     * The clone of the Compose file read, and the clone of the Git submodule that contains the Compose file. The
     * submodule step is in the same script, because a deploy key is removed when the script exits.
     *
     * @return array{script: string, git: string, composeFile: string, inSubmodule: bool}
     */
    private function composeFileCheckoutScript(string $uuid, bool $withoutFileContents): array
    {
        $checkoutDir = "/tmp/{$uuid}/checkout";
        ['command' => $cloneCommand, 'git' => $git] = $this->serverCheckout($uuid, $checkoutDir, $withoutFileContents);
        $composeFile = ltrim(rtrim($this->base_directory, '/').$this->docker_compose_location, '/');
        $submoduleCommand = $this->composeFileSubmoduleCommand($git, $composeFile, $checkoutDir);

        return [
            'script' => $submoduleCommand === null ? $cloneCommand : "{$cloneCommand} && {$submoduleCommand}",
            'git' => $git,
            'composeFile' => $composeFile,
            'inSubmodule' => $submoduleCommand !== null,
        ];
    }

    /**
     * The clone has no checkout and no submodules. If the Compose file is inside a submodule, this fills the
     * index (without a working tree) and clones only that submodule, with the credentials of the clone.
     *
     * The command is appended to the clone script, so it must not be a separate sh -c line.
     */
    private function composeFileSubmoduleCommand(string $git, string $composeFile, string $checkoutDir): ?string
    {
        if (! $this->settings?->is_git_submodules_enabled) {
            return null;
        }

        $depthFlag = $this->settings->is_git_shallow_clone_enabled ? ' --depth=1' : '';
        $escapedComposeFile = escapeshellarg($composeFile);

        return 'cd '.escapeshellarg($checkoutDir).' && git read-tree HEAD && '
            .'git ls-files -s | while read -r mode object stage path; do '
            ."if [ \"\$mode\" = 160000 ]; then case {$escapedComposeFile} in \"\$path\"/*) "
            ."{$git} submodule update --init --recursive{$depthFlag} -- \"\$path\" >/dev/null || exit 1 ;; esac; fi; done";
    }

    /**
     * Reads the Compose file from the repository and saves it only after validateDockerComposeForInjection()
     * accepts it, because the parser and the deployment build shell commands from parts of it.
     *
     * $loadedOnPageOpen is true when the user only opened a page: the file is then loaded only without new shared
     * variable references, because the user has not seen the content that the repository author wrote.
     *
     * @throws DeploymentException If the Compose file is not safe to use (the message is HTML-escaped)
     */
    public function loadComposeFile($isInit = false, ?string $restoreBaseDirectory = null, ?string $restoreDockerComposeLocation = null, bool $loadedOnPageOpen = false)
    {
        // Use provided restore values or capture current values as fallback
        $initialDockerComposeLocation = $restoreDockerComposeLocation ?? $this->docker_compose_location;
        $initialBaseDirectory = $restoreBaseDirectory ?? $this->base_directory;
        if ($isInit && $this->docker_compose_raw) {
            return;
        }
        $uuid = new_public_id();
        $workdir = rtrim($this->base_directory, '/');
        $composeFile = $this->docker_compose_location;
        $gitRemoteStatus = $this->getGitRemoteStatus(deployment_uuid: $uuid);
        if (! $gitRemoteStatus['is_accessible']) {
            throw new RuntimeException('Failed to read Git source. Please verify repository access and try again.'.$this->gitFailureReason('Failed to read Git source.', (string) $gitRemoteStatus['error']));
        }
        $commands = $this->composeFileReadCommands($uuid);
        try {
            $composeFileContent = instant_remote_process($commands, $this->destination->server);
            if ($composeFileContent === '__COOLIFY_COMPOSE_TOO_LARGE__' || strlen($composeFileContent) > self::MAX_DOCKER_COMPOSE_SIZE_BYTES) {
                throw new RuntimeException('Docker Compose file exceeds the 5 MiB size limit.');
            }
            if ($composeFileContent !== null && ComposeIncludeFlattener::hasIncludes($composeFileContent)) {
                instant_remote_process([$this->composeFileFullCheckoutCommand($uuid)], $this->destination->server);
                $composeFileContent = (new ComposeIncludeFlattener($this->destination->server, "/tmp/{$uuid}/checkout", "/tmp/{$uuid}/flat"))
                    ->flatten(ltrim("{$workdir}{$composeFile}", '/'), trim($workdir, '/'));
            }
        } catch (DeploymentException $e) {
            $this->docker_compose_location = $initialDockerComposeLocation;
            $this->base_directory = $initialBaseDirectory;
            $this->save();

            throw new DeploymentException(e("The Docker Compose file at {$workdir}{$composeFile} (branch: {$this->git_branch}) has an include that Coolify cannot use, so Coolify did not load it. {$e->getMessage()}"), previous: $e);
        } catch (\Exception $e) {
            // Restore original values on failure only
            $this->docker_compose_location = $initialDockerComposeLocation;
            $this->base_directory = $initialBaseDirectory;
            $this->save();

            if (str($e->getMessage())->contains('The Docker Compose file is a symbolic link.')) {
                throw new RuntimeException("Docker Compose file at $workdir$composeFile (branch: {$this->git_branch}) is a symbolic link. Coolify reads only regular files from the repository. Commit the file itself instead of a link to it.");
            }
            if (str($e->getMessage())->contains('No such file')) {
                throw new RuntimeException("Docker Compose file not found at: $workdir$composeFile (branch: {$this->git_branch})<br><br>Check if you used the right extension (.yaml or .yml) in the compose file name.");
            }
            if (str($e->getMessage())->contains('fatal: repository') && str($e->getMessage())->contains('does not exist')) {
                if ($this->deploymentType() === 'deploy_key') {
                    throw new RuntimeException('Your deploy key does not have access to the repository. Please check your deploy key and try again.');
                }
                throw new RuntimeException('Repository does not exist. Please check your repository URL and try again.');
            }
            if (str($e->getMessage())->contains('exceeds the 5 MiB size limit')) {
                throw $e;
            }
            throw new RuntimeException('Failed to read the Docker Compose file from the repository.'.$this->gitFailureReason('Failed to read the Docker Compose file from the repository.', $e->getMessage()));
        } finally {
            // Cleanup only - restoration happens in catch block
            $commands = collect([
                "rm -rf /tmp/{$uuid}",
            ]);
            instant_remote_process($commands, $this->destination->server, false);
        }
        if ($composeFileContent) {
            try {
                validateDockerComposeForInjection($composeFileContent);
                // A deployment reads the file without a logged-in user, so a new reference must be loaded by a user first.
                EnvironmentVariable::authorizeAddedSharedVariableReferencesInCompose($this, $this->docker_compose_raw, $composeFileContent, denyWithoutUser: true, denyEveryNewReference: $loadedOnPageOpen);
            } catch (ValidationException $e) {
                $this->docker_compose_location = $initialDockerComposeLocation;
                $this->base_directory = $initialBaseDirectory;
                $this->save();

                throw new DeploymentException(e("Coolify did not load the Docker Compose file at {$workdir}{$composeFile} (branch: {$this->git_branch}). {$e->getMessage()}"));
            } catch (\Exception $e) {
                $this->docker_compose_location = $initialDockerComposeLocation;
                $this->base_directory = $initialBaseDirectory;
                $this->save();

                throw new DeploymentException(e("The Docker Compose file at {$workdir}{$composeFile} (branch: {$this->git_branch}) is not safe to use, so Coolify did not load it. {$e->getMessage()}"));
            }

            return [
                'parsedServices' => $this->saveLoadedComposeFile($composeFileContent),
                'initialDockerComposeLocation' => $this->docker_compose_location,
            ];
        } else {
            // Restore original values before throwing
            $this->docker_compose_location = $initialDockerComposeLocation;
            $this->base_directory = $initialBaseDirectory;
            $this->save();

            throw new RuntimeException("Docker Compose file at $workdir$composeFile (branch: {$this->git_branch}) is empty.<br><br>Check that the file in the repository has content and that your changes are committed and pushed.");
        }
    }

    /**
     * Saves a Compose file that was read from the repository and validated, parses it, and drops the domains
     * of services that are no longer in it.
     */
    public function saveLoadedComposeFile(string $composeFileContent): mixed
    {
        $this->docker_compose_raw = $composeFileContent;
        $this->save();
        $parsedServices = $this->parse();
        if ($this->docker_compose_domains) {
            $this->reconcileDockerComposeDomains($parsedServices);
        }

        return $parsedServices;
    }

    private function reconcileDockerComposeDomains(mixed $parsedServices): void
    {
        $services = collect(data_get($parsedServices, 'services', []));
        $serviceNames = $services->keys()->map(fn ($name) => (string) $name)->all();

        if ($serviceNames === []) {
            return;
        }

        $decoded = json_decode($this->docker_compose_domains, true);
        $rekeyed = rekeyComposeDomainsToServiceNames(
            is_array($decoded) ? $decoded : [],
            $serviceNames,
        );

        $domains = collect($rekeyed)->filter(
            fn ($value, $key) => findComposeServiceName((string) $key, $serviceNames) !== null
        );

        $this->docker_compose_domains = $domains->isNotEmpty()
            ? json_encode($domains->all())
            : null;
        $this->save();
    }

    public function parseContainerLabels(?ApplicationPreview $preview = null)
    {
        $storedLabels = data_get($this, 'custom_labels');
        if (! $storedLabels) {
            return;
        }

        $customLabels = decodeBase64EncodedLabels($storedLabels);
        if ($customLabels === null && ! isBase64Encoded($storedLabels)) {
            $customLabels = $storedLabels;
        } elseif ($customLabels === null) {
            $customLabels = str(implode('|coolify|', generateLabelsApplication($this, $preview)))->replace('|coolify|', "\n");
        }

        $this->custom_labels = base64_encode($customLabels);
        $this->save();

        return $customLabels;
    }

    public function fqdns(): Attribute
    {
        return Attribute::make(
            get: fn () => is_null($this->fqdn)
                ? []
                : explode(',', $this->fqdn),
        );
    }

    /**
     * @param  string|null  $untrustedSshCommand  For an untrusted source: the SSH command without a key, used instead of
     *                                            $gitSshCommand also for the checkout, which downloads Git LFS objects.
     */
    protected function buildGitCheckoutCommand(string $target, string $gitSshCommand, ?string $gitConfigOptions = null, ?string $untrustedSshCommand = null): string
    {
        $escapedTarget = escapeshellarg($target);
        $gitCommand = $gitConfigOptions ? "git {$gitConfigOptions}" : 'git';
        $command = "{$gitCommand} checkout {$escapedTarget}";
        if ($untrustedSshCommand !== null) {
            $gitSshCommand = $untrustedSshCommand;
            $command = "GIT_SSH_COMMAND=\"{$gitSshCommand}\" {$command}";
        }

        if ($this->settings->is_git_submodules_enabled) {
            $command .= " && GIT_SSH_COMMAND=\"{$gitSshCommand}\" {$gitCommand} submodule update --init --recursive";
        }

        return $command;
    }

    private function parseWatchPaths($value)
    {
        if ($value) {
            $watch_paths = collect(explode("\n", $value))
                ->map(function (string $path): string {
                    // Trim whitespace
                    $path = trim($path);

                    if (str_starts_with($path, '!')) {
                        $negation = '!';
                        $pathWithoutNegation = substr($path, 1);
                        $pathWithoutNegation = ltrim(trim($pathWithoutNegation), '/');

                        return $negation.$pathWithoutNegation;
                    }

                    return ltrim($path, '/');
                })
                ->filter(function (string $path): bool {
                    return strlen($path) > 0;
                });

            return trim($watch_paths->implode("\n"));
        }
    }

    public function watchPaths(): Attribute
    {
        return Attribute::make(
            set: function ($value) {
                if ($value) {
                    return $this->parseWatchPaths($value);
                }
            }
        );
    }

    public function matchWatchPaths(Collection $modified_files, ?Collection $watch_paths): Collection
    {
        return self::matchPaths($modified_files, $watch_paths);
    }

    /**
     * Static method to match paths against watch patterns with negation support
     * Uses order-based matching: last matching pattern wins
     */
    public static function matchPaths(Collection $modified_files, ?Collection $watch_paths): Collection
    {
        if (is_null($watch_paths) || $watch_paths->isEmpty()) {
            return collect([]);
        }

        return $modified_files->filter(function ($file) use ($watch_paths) {
            $shouldInclude = null; // null means no patterns matched

            // Process patterns in order - last match wins
            foreach ($watch_paths as $pattern) {
                $pattern = trim($pattern);
                if (empty($pattern)) {
                    continue;
                }

                $isExclusion = str_starts_with($pattern, '!');
                $matchPattern = $isExclusion ? substr($pattern, 1) : $pattern;

                if (self::globMatch($matchPattern, $file)) {
                    // This pattern matches - it determines the current state
                    $shouldInclude = ! $isExclusion;
                }
            }

            // If no patterns matched and we only have exclusion patterns, include by default
            if ($shouldInclude === null) {
                // Check if we only have exclusion patterns
                $hasInclusionPatterns = $watch_paths->contains(fn ($p) => ! str_starts_with(trim($p), '!'));

                return ! $hasInclusionPatterns;
            }

            return $shouldInclude;
        })->values();
    }

    /**
     * Check if a path matches a glob pattern
     * Supports: *, **, ?, [abc], [!abc]
     */
    public static function globMatch(string $pattern, string $path): bool
    {
        $regex = self::globToRegex($pattern);

        // A pattern that is still not a valid regex (e.g. the reversed range "[z-a]") matches nothing.
        // It must not raise a warning: that would abort a webhook for every application of the push.
        return @preg_match($regex, $path) === 1;
    }

    /**
     * Convert a glob pattern to a regular expression
     */
    public static function globToRegex(string $pattern): string
    {
        $regex = '';
        $inGroup = false;
        $chars = str_split($pattern);
        $len = count($chars);

        for ($i = 0; $i < $len; $i++) {
            $c = $chars[$i];

            switch ($c) {
                case '*':
                    // Check for **
                    if ($i + 1 < $len && $chars[$i + 1] === '*') {
                        // ** matches any number of directories
                        $regex .= '.*';
                        $i++; // Skip next *
                        // Skip optional /
                        if ($i + 1 < $len && $chars[$i + 1] === '/') {
                            $i++;
                        }
                    } else {
                        // * matches anything except /
                        $regex .= '[^/]*';
                    }
                    break;

                case '?':
                    // ? matches any single character except /
                    $regex .= '[^/]';
                    break;

                case '[':
                    // A bracket that is never closed is a literal character
                    if (! $inGroup && strpos($pattern, ']', $i + 1) === false) {
                        $regex .= '\\[';
                        break;
                    }
                    // Character class
                    $inGroup = true;
                    $regex .= '[';
                    // Check for negation
                    if ($i + 1 < $len && ($chars[$i + 1] === '!' || $chars[$i + 1] === '^')) {
                        $regex .= '^';
                        $i++;
                    }
                    break;

                case ']':
                    if ($inGroup) {
                        $inGroup = false;
                        $regex .= ']';
                    } else {
                        $regex .= preg_quote($c, '#');
                    }
                    break;

                case '.':
                case '(':
                case ')':
                case '+':
                case '{':
                case '}':
                case '$':
                case '^':
                case '|':
                case '#':
                case '\\':
                    // Escape regex special characters and the delimiter
                    $regex .= '\\'.$c;
                    break;

                default:
                    $regex .= $c;
                    break;
            }
        }

        // Wrap in delimiters and anchors
        return '#^'.$regex.'$#';
    }

    public function normalizeWatchPaths(): void
    {
        if (is_null($this->watch_paths)) {
            return;
        }

        $normalized = $this->parseWatchPaths($this->watch_paths);
        if ($normalized !== $this->watch_paths) {
            $this->watch_paths = $normalized;
            $this->save();
        }
    }

    public function isWatchPathsTriggered(Collection $modified_files): bool
    {
        if (is_null($this->watch_paths)) {
            return false;
        }

        $this->normalizeWatchPaths();

        $watch_paths = collect(explode("\n", $this->watch_paths));

        if ($watch_paths->isEmpty()) {
            return false;
        }
        $matches = $this->matchWatchPaths($modified_files, $watch_paths);

        return $matches->count() > 0;
    }

    public function getFilesFromServer(bool $isInit = false)
    {
        getFilesystemVolumesFromServer($this, $isInit);
    }

    public function parseHealthcheckFromDockerfile($dockerfile, bool $isInit = false)
    {
        $healthcheckCommand = dockerfileHealthcheckInstruction($dockerfile, $this->dockerfile_target_build);
        $hasHealthcheck = $healthcheckCommand !== null;

        // Always check if healthcheck was removed, regardless of health_check_enabled setting
        if (! $hasHealthcheck && $this->custom_healthcheck_found) {
            $this->resetCustomHealthcheck();

            return;
        }

        if ($hasHealthcheck && ($this->isHealthcheckDisabled() || $isInit)) {
            // Set only the options that the HEALTHCHECK has, so the others keep their value. A new application
            // has no health check values loaded yet, and copying those would write null over the column defaults.
            foreach (dockerfileHealthcheckOptions($healthcheckCommand) as $option => $value) {
                if ($value !== null) {
                    $this->{"health_check_{$option}"} = $value;
                }
            }
            $this->custom_healthcheck_found = true;
            $this->save();
        }
    }

    /**
     * Read the HEALTHCHECK of a pulled Docker image from the output of
     * `docker inspect --format '{{json .Config.Healthcheck}}'`. Docker gives the durations in
     * nanoseconds and leaves out zero values, which mean the Docker defaults (30s, 30s, 0s, 3 retries).
     */
    public function parseHealthcheckFromImage(?string $inspectOutput): void
    {
        $healthcheck = json_decode(trim((string) $inspectOutput), true);
        $test = is_array($healthcheck) ? ($healthcheck['Test'] ?? null) : null;
        $hasHealthcheck = is_array($test) && $test !== [] && strtoupper((string) $test[0]) !== 'NONE';

        if (! $hasHealthcheck) {
            if ($this->custom_healthcheck_found) {
                $this->resetCustomHealthcheck();
            }

            return;
        }

        $seconds = fn (string $key, int $default): int => isset($healthcheck[$key]) && $healthcheck[$key] > 0
            ? max(1, intdiv((int) $healthcheck[$key], 1_000_000_000))
            : $default;

        $this->health_check_interval = $seconds('Interval', 30);
        $this->health_check_timeout = $seconds('Timeout', 30);
        $this->health_check_start_period = $seconds('StartPeriod', 0);
        $this->health_check_retries = isset($healthcheck['Retries']) && $healthcheck['Retries'] > 0 ? (int) $healthcheck['Retries'] : 3;
        $this->custom_healthcheck_found = true;
        $this->save();
    }

    private function resetCustomHealthcheck(): void
    {
        $this->custom_healthcheck_found = false;
        $this->health_check_interval = 5;
        $this->health_check_timeout = 5;
        $this->health_check_retries = 10;
        $this->health_check_start_period = 5;
        $this->save();
    }

    public function getLimits(): array
    {
        return [
            'limits_memory' => $this->limits_memory,
            'limits_memory_swap' => $this->limits_memory_swap,
            'limits_memory_swappiness' => $this->limits_memory_swappiness,
            'limits_memory_reservation' => $this->limits_memory_reservation,
            'limits_cpus' => $this->limits_cpus,
            'limits_cpuset' => $this->limits_cpuset,
            'limits_cpu_shares' => $this->limits_cpu_shares,
        ];
    }

    private function urlHostWithPort(array $url): string
    {
        $host = $url['host'] ?? '';
        $port = isset($url['port']) ? ":{$url['port']}" : '';

        return "{$host}{$port}";
    }

    public function generateConfig($is_json = false)
    {
        $generator = new ConfigurationGenerator($this);

        if ($is_json) {
            return $generator->toJson();
        }

        return $generator->toArray();
    }

    public function setConfig($config)
    {
        $validator = Validator::make(['config' => $config], [
            'config' => 'required|json',
        ]);
        if ($validator->fails()) {
            throw new \Exception('Invalid JSON format');
        }
        $config = json_decode($config, true);

        $deepValidator = Validator::make(['config' => $config], [
            'config.build_pack' => 'required|string',
            'config.base_directory' => 'required|string',
            'config.publish_directory' => 'required|string',
            'config.ports_exposes' => ['nullable', ...ValidationPatterns::exposedPortsRules()],
            'config.settings.is_static' => 'required|boolean',
        ]);
        if ($deepValidator->fails()) {
            throw new \Exception('Invalid data');
        }
        $config = $deepValidator->validated()['config'];

        try {
            $settings = data_get($config, 'settings', []);
            data_forget($config, 'settings');
            $this->update($config);
            $this->settings()->update($settings);
        } catch (\Exception $e) {
            throw new \Exception('Failed to update application settings');
        }
    }

    /**
     * The server of a deployment when it is the destination server or an additional server of the application.
     */
    public function deploymentServer(ApplicationDeploymentQueue $deployment): ?Server
    {
        return collect([$this->destination?->server])
            ->concat($this->additional_servers()->get())
            ->filter(fn ($server): bool => $server instanceof Server)
            ->first(fn (Server $server): bool => (int) $server->id === (int) $deployment->server_id);
    }
}
