<?php

namespace App\Services\ClusterMove;

use App\Actions\Node\Build\CreateClusterGitWorkload;
use App\Actions\Node\CreateClusterDatabaseWorkload;
use App\Actions\Node\CreateClusterDockerImageWorkload;
use App\Actions\Node\CreateNodeVolume;
use App\Actions\Node\EnsureNodeWorkloadDnsNames;
use App\Actions\Node\ManageNodeDatabaseBackups;
use App\Actions\Node\ReadImageArchitectures;
use App\Actions\Node\UpdateNodeDatabaseSsl;
use App\Actions\Node\UpdateNodeWorkloadProxyOptions;
use App\Actions\Node\UpdateNodeWorkloadResources;
use App\Actions\Node\UpdateNodeWorkloadRuntimeOptions;
use App\Actions\Node\UpdateNodeWorkloadSettings;
use App\Enums\NodeDatabaseType;
use App\Enums\NodeGitSourceKind;
use App\Enums\NodeWorkloadDesiredState;
use App\Enums\NodeWorkloadSourceType;
use App\Models\Application;
use App\Models\ClusterMove;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeVolume;
use App\Models\NodeWorkload;
use App\Models\PersonalAccessToken;
use App\Models\PrivateKey;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\User;
use App\Support\DomainPortOverrides;
use App\Support\NodeRuntimeOptions;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\MessageBag;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use RuntimeException;
use Throwable;
use Visus\Cuid2\Cuid2;

/**
 * Writes the cluster resource of a v4 application or database (decision 0041), and checks a v4
 * resource against the rules of a cluster before anything changes. ClusterMoveCoverage records the
 * decision for every v4 column. The data of the volumes is copied later by the move job; the
 * cluster resource stays stopped until then.
 */
final class ClusterMoveMapper
{
    /** @var array<class-string<Model>, NodeDatabaseType> */
    public const DATABASE_TYPES = [
        StandalonePostgresql::class => NodeDatabaseType::POSTGRESQL,
        StandaloneMysql::class => NodeDatabaseType::MYSQL,
        StandaloneMariadb::class => NodeDatabaseType::MARIADB,
        StandaloneMongodb::class => NodeDatabaseType::MONGODB,
        StandaloneRedis::class => NodeDatabaseType::REDIS,
        StandaloneKeydb::class => NodeDatabaseType::KEYDB,
        StandaloneDragonfly::class => NodeDatabaseType::DRAGONFLY,
        StandaloneClickhouse::class => NodeDatabaseType::CLICKHOUSE,
    ];

    /** The Sentinel command that writes the copied data into a volume. */
    public const VOLUME_IMPORT = 'volume.import.v1';

    public static function supports(Model $resource): bool
    {
        return $resource instanceof Application || $resource instanceof Service || isset(self::DATABASE_TYPES[$resource::class]);
    }

    /**
     * The reasons why the resource cannot move to the cluster now, empty when it can. Nothing changes.
     *
     * @return list<string>
     */
    public static function check(Model $resource, NodeCluster $cluster, ?Node $targetNode, User $user): array
    {
        $reasons = [];
        $active = ClusterMove::latestOf($resource);
        if ($active !== null && in_array($active->status, [ClusterMove::RUNNING, ClusterMove::COMPLETED], true)) {
            return ['This resource has a move to a cluster already. Open the cluster resource, or use Move back first.'];
        }
        if ((int) $cluster->team_id !== (int) $resource->team()?->id) {
            return ['The cluster does not belong to the team of this resource.'];
        }
        if (! $cluster->acceptsNewResources()) {
            $reasons[] = 'The cluster network is not ready.';
        }
        if (ClusterMoveStackMapper::supports($resource)) {
            return [...$reasons, ...ClusterMoveStackMapper::check($resource, $cluster, $targetNode, $user)];
        }
        if ($resource instanceof Application) {
            $reasons = [...$reasons, ...self::applicationReasons($resource)];
        } elseif (! isset(self::DATABASE_TYPES[$resource::class])) {
            $reasons[] = 'This database type does not run on a cluster.';
        }
        if ($reasons !== []) {
            return $reasons;
        }

        try {
            $node = CreateClusterDockerImageWorkload::placementNode($cluster, $targetNode, self::architectures($resource, $cluster), $user);
        } catch (Throwable $exception) {
            return [$exception->getMessage()];
        }
        if (self::dataSources($resource) !== [] && $node->supportsCapability(self::VOLUME_IMPORT) !== true) {
            $reasons[] = "The server {$node->name} cannot receive the data of the volumes. Upgrade Sentinel on the server to a version with ".self::VOLUME_IMPORT.'.';
        }
        if (count(self::dataSources($resource)) > NodeVolume::MAX_PER_WORKLOAD) {
            $reasons[] = 'A cluster resource can have at most '.NodeVolume::MAX_PER_WORKLOAD.' volumes.';
        }

        return $reasons;
    }

    /** @return list<string> */
    private static function applicationReasons(Application $application): array
    {
        $reasons = [];
        $buildPack = $application->build_pack;
        if ($buildPack === 'nixpacks') {
            return ['Nixpacks applications cannot move to a cluster. Change the build pack to Railpack or Dockerfile, deploy the application once, and move it then.'];
        }
        if ($application->is_archive_source) {
            return ['Static archive applications cannot move to a cluster yet.'];
        }
        if ($buildPack !== 'dockerimage' && blank($application->dockerfile)) {
            try {
                [$repository, $credential] = self::gitSource($application);
                CreateClusterGitWorkload::ensureSource($application->environment->project, $repository, $credential);
            } catch (Throwable $exception) {
                $reasons[] = $exception->getMessage();
            }
        }
        try {
            NodeRuntimeOptions::parseDockerRunOptions($application->custom_docker_run_options);
        } catch (RuntimeException $exception) {
            $reasons[] = 'Custom Docker options: '.$exception->getMessage();
        }

        return $reasons;
    }

    /**
     * The CPU architectures that the placement must match (decision 0020).
     *
     * @return list<string>|null
     */
    private static function architectures(Model $resource, NodeCluster $cluster): ?array
    {
        if ($resource instanceof Application && $resource->build_pack !== 'dockerimage') {
            return $cluster->builderArchitectures();
        }

        return ReadImageArchitectures::run(self::image($resource));
    }

    /** The image of a Docker image application or a database. */
    public static function image(Model $resource): string
    {
        if ($resource instanceof Application) {
            $tag = (string) ($resource->docker_registry_image_tag ?: 'latest');

            return CreateClusterDockerImageWorkload::qualifiedImage($resource->docker_registry_image_name.(str_starts_with($tag, 'sha256:') ? '@'.$tag : ':'.$tag));
        }

        return CreateClusterDockerImageWorkload::qualifiedImage((string) $resource->image);
    }

    /**
     * The repository URL and the credential of the cluster application, from the v4 source.
     *
     * @return array{0: string, 1: GithubApp|GitlabApp|GiteaApp|PrivateKey|null}
     */
    public static function gitSource(Application $application): array
    {
        $repository = trim((string) $application->git_repository);
        if ($application->private_key_id !== null) {
            $key = PrivateKey::query()->find($application->private_key_id) ?? throw new RuntimeException('The deploy key of the application does not exist.');

            return [$repository, $key];
        }
        $source = $application->source;
        $credential = ($source instanceof GithubApp || $source instanceof GitlabApp || $source instanceof GiteaApp) && ! $source->is_public ? $source : null;
        if (! preg_match('#^[a-z]+://#i', $repository)) {
            $base = rtrim((string) ($source?->html_url ?? 'https://github.com'), '/');
            $repository = $base.'/'.ltrim($repository, '/');
        }

        return [$repository, $credential];
    }

    /**
     * The data that the move copies: each v4 volume, bind mount, and directory mount, with the
     * mount path in the container. `source` is a Docker volume name or a host path on the v4 server.
     *
     * @return list<array{name: string, source: string, host_path: bool, mount_path: string}>
     */
    public static function dataSources(Model $resource): array
    {
        $sources = $resource->persistentStorages()->get()
            ->map(fn (LocalPersistentVolume $volume): array => [
                'name' => (string) $volume->name,
                'source' => filled($volume->host_path) ? (string) $volume->host_path : (string) $volume->name,
                'host_path' => filled($volume->host_path),
                'mount_path' => (string) $volume->mount_path,
            ]);
        $directories = $resource->fileStorages()->where('is_directory', true)->get()
            ->map(fn (LocalFileVolume $directory): array => [
                'name' => basename((string) $directory->mount_path) ?: 'data',
                'source' => (string) $directory->fs_path,
                'host_path' => true,
                'mount_path' => (string) $directory->mount_path,
            ]);

        return $sources->concat($directories)->values()->all();
    }

    /**
     * The v4 data and the cluster volume that receives it, for the copies of a move.
     *
     * @return list<array{source: array{name: string, source: string, host_path: bool, mount_path: string}, volume: NodeVolume}>
     */
    public static function dataPairs(ClusterMove $move, Model $resource): array
    {
        if ($move->stack !== null) {
            return ClusterMoveStackMapper::dataPairs($resource, $move->stack);
        }
        $workload = $move->workload ?? throw new RuntimeException('The cluster resource of the move no longer exists.');
        $volumes = $workload->volumes()->whereNull('detached_at')->with('node')->get()->keyBy('mount_path');

        return array_map(function (array $source) use ($volumes): array {
            $volume = $volumes->get((string) CreateNodeVolume::normalizeMountPath($source['mount_path']))
                ?? throw new RuntimeException("The cluster resource has no volume for {$source['mount_path']}.");

            return ['source' => $source, 'volume' => $volume];
        }, self::dataSources($resource));
    }

    /**
     * The settings of the resource that the cluster resource does not have and that have a value.
     *
     * @return list<string>
     */
    public static function lostSettings(Model $resource): array
    {
        if (ClusterMoveStackMapper::supports($resource)) {
            return ClusterMoveStackMapper::lostSettings($resource);
        }
        $lost = ClusterMoveCoverage::lostSettings($resource->getTable(), $resource->getAttributes());
        if ($resource instanceof Application) {
            $lost = [...$lost, ...ClusterMoveCoverage::lostSettings('application_settings', $resource->settings?->getAttributes() ?? [])];
            $git = $resource->build_pack !== 'dockerimage';
            if ($git && (filled($resource->limits_memory) && $resource->limits_memory !== '0' || filled($resource->limits_cpus) && $resource->limits_cpus !== '0')) {
                $lost[] = 'Resource limits (set them after the first deploy)';
            }
            if ($git && filled($resource->start_command)) {
                $lost[] = 'Start command (set it after the first deploy)';
            }
            if (filled($resource->maintenance_page) && strlen((string) $resource->maintenance_page) > NodeWorkload::MAINTENANCE_PAGE_MAX_BYTES) {
                $lost[] = 'Custom maintenance page larger than '.(NodeWorkload::MAINTENANCE_PAGE_MAX_BYTES / 1024).' KB (the cluster uses the default page)';
            }
            if ($resource->settings?->is_container_label_readonly_enabled === false && filled($resource->custom_labels)) {
                $lost[] = 'Edited proxy labels (the cluster ingress makes its own routes; other container labels move)';
            }
            if ($git && filled($resource->git_https_username)) {
                $lost[] = 'HTTPS credentials of the repository';
            }
            if (collect($resource->fqdns)->contains(fn (string $url): bool => self::isGeneratedDomain($resource->destination?->server, $url))) {
                $lost[] = 'Generated sslip.io domain of the v4 server';
            }
        } else {
            $backups = ScheduledDatabaseBackup::query()->where('database_type', $resource->getMorphClass())->where('database_id', $resource->id)->get();
            if ($backups->contains(fn (ScheduledDatabaseBackup $backup): bool => ! $backup->save_s3 || $backup->s3_storage_id === null)) {
                $lost[] = 'Backup schedules without S3 storage (cluster databases back up only to S3; enable S3 on the schedule to move it)';
            }
            if ($backups->contains(fn (ScheduledDatabaseBackup $backup): bool => $backup->s3Storages()->where('s3_storages.id', '!=', $backup->s3_storage_id)->exists())) {
                $lost[] = 'Additional S3 storages of backup schedules (a cluster backup schedule uses one S3 storage)';
            }
        }
        if ($resource->fileStorages()->where('is_directory', false)->where('is_host_file', true)->exists()) {
            $lost[] = 'Mounts of host files';
        }

        return array_values(array_unique($lost));
    }

    /** A sslip.io domain of the address of the v4 server, which does not reach the cluster. */
    public static function isGeneratedDomain(?Server $server, string $url): bool
    {
        $host = strtolower((string) parse_url(trim($url), PHP_URL_HOST));
        $ip = (string) $server?->ip;

        return str_ends_with($host, '.sslip.io') && $ip !== '' && str_contains($host, $ip);
    }

    /**
     * The routes of the cluster domains, from the v4 domains. Generated sslip.io domains of the v4
     * server are left out. The container port is the port in the URL, then the port override of
     * the domain, then the first exposed port.
     *
     * @return list<array{scheme: string, host: string, port: int, path: string, noindex: bool}>
     */
    public static function routes(Application $application, ?string $fqdn = null): array
    {
        $exposed = (int) (collect($application->settings?->is_static ? [80] : $application->ports_exposes_array)->first() ?: 80);

        return self::urlRoutes((string) ($fqdn ?? $application->fqdn), $application->destination?->server, $exposed, (array) ($application->domain_port_overrides ?? []), (array) ($application->noindex_domains ?? []));
    }

    /**
     * The routes of comma-separated v4 URLs, without the generated sslip.io domains of the v4 server.
     *
     * @param  array<string, int|string>  $portOverrides  v4 `domain_port_overrides`, by the URL without its port.
     * @param  list<string>  $noindex  v4 `noindex_domains`.
     * @return list<array{scheme: string, host: string, port: int, path: string, noindex: bool}>
     */
    public static function urlRoutes(string $urls, ?Server $server, int $defaultPort, array $portOverrides = [], array $noindex = []): array
    {
        $noindex = array_map('strtolower', $noindex);

        return collect(explode(',', $urls))
            ->map(fn (string $url): string => trim($url))
            ->filter(fn (string $url): bool => $url !== '' && ! self::isGeneratedDomain($server, $url))
            ->map(function (string $url) use ($defaultPort, $portOverrides, $noindex): array {
                $parts = parse_url(str_contains($url, '://') ? $url : 'https://'.$url) ?: [];
                $host = strtolower((string) ($parts['host'] ?? ''));
                $override = $portOverrides[DomainPortOverrides::withoutPort($url)] ?? null;

                return [
                    'scheme' => strtolower((string) ($parts['scheme'] ?? 'https')),
                    'host' => $host,
                    'port' => (int) ($parts['port'] ?? $override ?? $defaultPort),
                    'path' => rtrim((string) ($parts['path'] ?? ''), '/'),
                    'noindex' => in_array($host, $noindex, true) || in_array(strtolower($url), $noindex, true),
                ];
            })
            ->filter(fn (array $route): bool => $route['host'] !== '')
            ->values()
            ->all();
    }

    /**
     * Creates the stopped cluster resource with the v4 settings. Throws without a change when a
     * setting breaks a cluster rule.
     *
     * @throws RuntimeException|ValidationException
     */
    public static function create(Model $resource, Environment $environment, NodeCluster $cluster, ?Node $targetNode, User $user): NodeWorkload
    {
        $architectures = self::architectures($resource, $cluster);
        $project = $environment->project;
        CreateClusterDockerImageWorkload::ensureMayCreate($user, $environment, $targetNode);

        return DB::transaction(function () use ($resource, $environment, $project, $cluster, $targetNode, $user, $architectures): NodeWorkload {
            $node = CreateClusterDockerImageWorkload::placementNode($cluster, $targetNode, $architectures, $user);
            $attributes = [
                'team_id' => $project->team_id,
                'project_id' => $project->id,
                'environment_id' => $environment->id,
                'name' => CreateClusterDockerImageWorkload::uniqueName($environment, (string) $resource->name),
                'description' => $resource->description,
                'desired_state' => NodeWorkloadDesiredState::STOPPED,
                'redact_all_env_values_in_logs' => (bool) ($resource instanceof Application ? ($resource->settings?->redact_all_env_values_in_logs ?? true) : ($resource->redact_all_env_values_in_logs ?? true)),
                'include_coolify_default_variables' => (bool) ($resource instanceof Application ? ($resource->settings?->include_coolify_default_variables ?? false) : ($resource->include_coolify_default_variables ?? false)),
            ];
            $workload = $resource instanceof Application
                ? self::createApplication($resource, $attributes)
                : self::createDatabase($resource, $attributes);
            $workload->nodes()->attach($node);
            EnsureNodeWorkloadDnsNames::run($node);

            foreach (self::dataSources($resource) as $source) {
                // The copy writes the data on this server, so the first deploy must use it.
                CreateNodeVolume::run($workload, self::volumeName($source['name']), $source['mount_path'])->update(['node_id' => $node->id]);
            }
            self::copyVariables($resource, $workload);
            self::copyScheduledTasks($resource, $workload);
            $workload->tags()->sync($resource->tags()->pluck('tags.id')->all());
            self::copyResourceGrants((string) $resource->uuid, (string) $workload->uuid, (int) $workload->team_id);

            if ($resource instanceof Application) {
                self::applyApplicationOptions($resource, $workload->refresh(), $user);
            } else {
                self::applyDatabaseOptions($resource, $workload->refresh(), $user);
            }

            return $workload->refresh();
        });
    }

    /** @param  array<string, mixed>  $attributes */
    private static function createApplication(Application $application, array $attributes): NodeWorkload
    {
        $settings = $application->settings;
        $common = [
            ...$attributes,
            ...self::healthCheck($application),
            'is_env_sorting_enabled' => (bool) ($settings?->is_env_sorting_enabled ?? false),
            'force_https' => (bool) ($settings?->is_force_https_enabled ?? true),
            'permanent_redirect' => (bool) ($settings?->is_permanent_redirect_enabled ?? true),
            'www_redirect' => in_array($application->redirect, ['www', 'non-www', 'both'], true) ? $application->redirect : 'both',
            'is_gzip_enabled' => (bool) ($settings?->is_gzip_enabled ?? true),
            'is_stripprefix_enabled' => (bool) ($settings?->is_stripprefix_enabled ?? true),
            ...self::stickySessions($application),
            ...self::maintenance($application),
            'watch_paths' => $application->watch_paths,
            'preview_url_template' => filled($application->preview_url_template) ? $application->preview_url_template : NodeWorkload::DEFAULT_PREVIEW_URL_TEMPLATE,
            'preview_deployments_enabled' => (bool) ($settings?->is_preview_deployments_enabled ?? false),
            'preview_uses_production_values' => (bool) ($settings?->use_production_values_in_previews ?? true),
            'is_auto_deploy_enabled' => (bool) ($settings?->is_auto_deploy_enabled ?? true),
            'is_auto_cancel_queued_deployments_enabled' => (bool) ($settings?->is_auto_cancel_queued_deployments_enabled ?? true),
            'is_auto_cancel_building_deployments_enabled' => (bool) ($settings?->is_auto_cancel_building_deployments_enabled ?? false),
            'manual_webhook_secret_github' => $application->manual_webhook_secret_github,
            'manual_webhook_secret_gitlab' => $application->manual_webhook_secret_gitlab,
            'manual_webhook_secret_bitbucket' => $application->manual_webhook_secret_bitbucket,
            'manual_webhook_secret_gitea' => $application->manual_webhook_secret_gitea,
        ];

        if ($application->build_pack === 'dockerimage') {
            $workload = NodeWorkload::query()->create([...$common, 'source_type' => NodeWorkloadSourceType::IMAGE]);
            $errors = new MessageBag;
            $command = UpdateNodeWorkloadSettings::parseStartCommand((string) $application->start_command, $errors);
            if ($errors->isNotEmpty()) {
                throw new RuntimeException('Start command: '.$errors->first());
            }
            $workload->createRevision(self::image($application), array_filter(['command' => $command, 'restart_policy' => 'unless-stopped']));
            UpdateNodeWorkloadResources::run($workload, self::resources($application));

            return $workload;
        }

        if (filled($application->dockerfile)) {
            return NodeWorkload::query()->create([
                ...$common,
                'source_type' => NodeWorkloadSourceType::DOCKERFILE_INLINE,
                'dockerfile' => $application->dockerfile,
                'build_target' => $application->dockerfile_target_build,
            ]);
        }

        [$repository, $credential] = self::gitSource($application);
        $sourceType = match (true) {
            (bool) $settings?->is_static || $application->build_pack === 'static' => NodeWorkloadSourceType::STATIC,
            $application->build_pack === 'dockerfile' => NodeWorkloadSourceType::DOCKERFILE,
            $application->build_pack === 'railpack' => NodeWorkloadSourceType::RAILPACK,
            default => throw new RuntimeException("The build pack {$application->build_pack} cannot move to a cluster."),
        };

        return NodeWorkload::query()->create([
            ...$common,
            'source_type' => $sourceType,
            'git_repository' => $repository,
            'git_branch' => $application->git_branch,
            'git_commit_sha' => filled($application->git_commit_sha) && strtoupper((string) $application->git_commit_sha) !== 'HEAD' ? $application->git_commit_sha : null,
            ...NodeGitSourceKind::attributesFor($credential),
            'base_directory' => filled($application->base_directory) && trim((string) $application->base_directory, ' /') !== '' ? trim((string) $application->base_directory, ' /') : null,
            'dockerfile_location' => $sourceType === NodeWorkloadSourceType::DOCKERFILE && filled($application->dockerfile_location) ? ltrim(trim((string) $application->dockerfile_location), '/') : null,
            'publish_directory' => $sourceType === NodeWorkloadSourceType::STATIC ? CreateClusterGitWorkload::publishDirectory($application->publish_directory) : null,
            'build_target' => $sourceType === NodeWorkloadSourceType::DOCKERFILE ? $application->dockerfile_target_build : null,
            'is_git_submodules_enabled' => (bool) ($settings?->is_git_submodules_enabled ?? true),
            'is_git_lfs_enabled' => (bool) ($settings?->is_git_lfs_enabled ?? true),
            'is_git_shallow_clone_enabled' => (bool) ($settings?->is_git_shallow_clone_enabled ?? true),
        ]);
    }

    /** @return array<string, mixed> The v4 health check, with the same column names. */
    private static function healthCheck(Model $resource): array
    {
        $columns = ['health_check_enabled', 'health_check_type', 'health_check_command', 'health_check_method', 'health_check_scheme', 'health_check_host', 'health_check_port', 'health_check_path', 'health_check_return_code', 'health_check_response_text', 'health_check_interval', 'health_check_timeout', 'health_check_retries', 'health_check_start_period', 'custom_healthcheck_found'];

        return collect($resource->only($columns))->reject(fn ($value): bool => $value === null)->all();
    }

    /** @param  array<string, mixed>  $attributes */
    private static function createDatabase(Model $database, array $attributes): NodeWorkload
    {
        $type = self::DATABASE_TYPES[$database::class];
        $intervals = collect($database->only(['health_check_interval', 'health_check_timeout', 'health_check_retries', 'health_check_start_period']))->reject(fn ($value): bool => $value === null)->all();
        $workload = NodeWorkload::query()->create([
            ...$attributes,
            'source_type' => NodeWorkloadSourceType::IMAGE,
            'database_type' => $type,
            ...$type->healthCheckSettings(),
            ...$intervals,
            'database_config' => self::databaseConfig($database),
            'database_init_scripts' => $database instanceof StandalonePostgresql ? self::initScripts($database) : null,
        ]);
        $workload->createRevision(self::image($database), array_filter(['command' => $type->startCommand(), 'restart_policy' => 'unless-stopped']));
        foreach ($type->credentials() as $credential) {
            $value = self::credential($database, $credential['key']);
            CreateClusterDatabaseWorkload::storeCredential($workload, $credential, $value ?? $credential['default'] ?? Str::password(length: 64, symbols: false));
        }
        UpdateNodeWorkloadResources::run($workload, self::resources($database));

        return $workload;
    }

    /** The value of a credential variable of the cluster database, from the v4 columns. */
    private static function credential(Model $database, string $key): ?string
    {
        $value = match ($key) {
            'POSTGRES_USER' => $database->postgres_user,
            'POSTGRES_PASSWORD' => $database->postgres_password,
            'POSTGRES_DB' => $database->postgres_db,
            'MYSQL_ROOT_PASSWORD' => $database->mysql_root_password,
            'MYSQL_USER' => $database->mysql_user,
            'MYSQL_PASSWORD' => $database->mysql_password,
            'MYSQL_DATABASE' => $database->mysql_database,
            'MARIADB_ROOT_PASSWORD' => $database->mariadb_root_password,
            'MARIADB_USER' => $database->mariadb_user,
            'MARIADB_PASSWORD' => $database->mariadb_password,
            'MARIADB_DATABASE' => $database->mariadb_database,
            'MONGO_INITDB_ROOT_USERNAME' => $database->mongo_initdb_root_username,
            'MONGO_INITDB_ROOT_PASSWORD' => $database->mongo_initdb_root_password,
            'MONGO_INITDB_DATABASE' => $database->mongo_initdb_database,
            'REDIS_USERNAME' => $database instanceof StandaloneRedis ? $database->redis_username : null,
            'REDIS_PASSWORD' => match (true) {
                $database instanceof StandaloneRedis => $database->redis_password,
                $database instanceof StandaloneKeydb => $database->keydb_password,
                $database instanceof StandaloneDragonfly => $database->dragonfly_password,
                default => null,
            },
            'CLICKHOUSE_USER' => $database->clickhouse_admin_user,
            'CLICKHOUSE_PASSWORD' => $database->clickhouse_admin_password,
            'CLICKHOUSE_DB' => $database->clickhouse_db,
            default => null,
        };

        return filled($value) ? (string) $value : null;
    }

    private static function databaseConfig(Model $database): ?string
    {
        $config = match (true) {
            $database instanceof StandalonePostgresql => $database->postgres_conf,
            $database instanceof StandaloneMysql => $database->mysql_conf,
            $database instanceof StandaloneMariadb => $database->mariadb_conf,
            $database instanceof StandaloneMongodb => $database->mongo_conf,
            $database instanceof StandaloneRedis => $database->redis_conf,
            $database instanceof StandaloneKeydb => $database->keydb_conf,
            default => null,
        };
        if (filled($config) && base64_encode((string) base64_decode((string) $config, true)) === $config) {
            // v4 stores some configurations base64 encoded.
            $config = base64_decode((string) $config);
        }

        return filled($config) ? (string) $config : null;
    }

    /** @return list<array{filename: string, content: string}>|null */
    private static function initScripts(StandalonePostgresql $database): ?array
    {
        $scripts = collect((array) ($database->init_scripts ?? []))
            ->filter(fn ($script): bool => is_array($script) && filled($script['filename'] ?? null))
            ->map(fn (array $script): array => ['filename' => basename((string) $script['filename']), 'content' => (string) ($script['content'] ?? '')])
            ->values()
            ->all();

        return $scripts === [] ? null : $scripts;
    }

    /**
     * The cluster resources from the v4 limits. A v4 value of 0 is no limit.
     *
     * @return array{cpu_limit: ?float, cpu_reservation: ?float, memory_limit_bytes: ?int, memory_reservation_bytes: ?int}
     */
    public static function resources(Model $resource): array
    {
        $cpus = (float) ($resource->limits_cpus ?? 0);

        return [
            'cpu_limit' => $cpus > 0 ? $cpus : null,
            'cpu_reservation' => null,
            'memory_limit_bytes' => self::bytes($resource->limits_memory),
            'memory_reservation_bytes' => self::bytes($resource->limits_memory_reservation),
        ];
    }

    /** `512m`, `1g`, or a number of bytes as Docker reads them; null for 0 or no value. */
    public static function bytes(mixed $value): ?int
    {
        if (! preg_match('/^\s*(\d+(?:\.\d+)?)\s*([bkmg]?)b?\s*$/i', (string) $value, $matches)) {
            return null;
        }
        $bytes = (int) round((float) $matches[1] * match (strtolower($matches[2])) {
            'k' => 1024,
            'm' => 1024 ** 2,
            'g' => 1024 ** 3,
            default => 1,
        });

        return $bytes > 0 ? $bytes : null;
    }

    /** A cluster volume name from the v4 volume name (CreateNodeVolume::nameRules()). */
    public static function volumeName(string $name): string
    {
        $name = trim((string) preg_replace('/[^\pL\pN ._-]+/u', '-', $name), ' -');

        return mb_substr($name !== '' ? $name : 'data', 0, 255);
    }

    /**
     * Copies the environment variables, also the preview values of an application. A database keeps
     * the credentials that createDatabase() stored. The copies keep the flags and the encrypted values.
     */
    private static function copyVariables(Model $resource, NodeWorkload $workload): void
    {
        $existing = $workload->environment_variables()->pluck('key')->all();
        EnvironmentVariable::query()
            ->where('resourceable_type', $resource->getMorphClass())
            ->where('resourceable_id', $resource->getKey())
            ->get()
            ->reject(fn (EnvironmentVariable $variable): bool => ! $variable->is_preview && in_array($variable->key, $existing, true))
            ->each(function (EnvironmentVariable $variable) use ($workload): void {
                $copy = $variable->replicate(['uuid']);
                // saveQuietly skips the creating event that sets the UUID.
                $copy->uuid = (string) new Cuid2;
                $copy->resourceable_type = $workload->getMorphClass();
                $copy->resourceable_id = $workload->id;
                $copy->saveQuietly();
            });
    }

    private static function copyScheduledTasks(Model $resource, NodeWorkload $workload): void
    {
        if (! $resource instanceof Application) {
            return;
        }
        $resource->scheduled_tasks()->get()->each(function (ScheduledTask $task) use ($workload): void {
            ScheduledTask::query()->create([
                'name' => $task->name,
                'command' => $task->command,
                'frequency' => $task->frequency,
                'timeout' => $task->timeout,
                'enabled' => $task->enabled,
                'use_shell' => $task->use_shell ?? true,
                'node_workload_id' => $workload->id,
                'team_id' => $workload->team_id,
            ]);
        });
    }

    /**
     * Gives each member and API token with a grant on the v4 resource the same grant on the cluster
     * resource. Grants point to resources by UUID.
     */
    public static function copyResourceGrants(string $fromUuid, string $toUuid, int $teamId): void
    {
        $copy = function (mixed $grants) use ($fromUuid, $toUuid): ?array {
            $grants = is_string($grants) ? json_decode($grants, true) : $grants;
            if (! is_array($grants)) {
                return null;
            }
            $added = collect($grants)
                ->filter(fn ($grant): bool => is_array($grant) && ($grant['scope'] ?? null) === 'resource' && ($grant['uuid'] ?? null) === $fromUuid)
                ->map(fn (array $grant): array => [...$grant, 'uuid' => $toUuid])
                ->values()
                ->all();

            return $added === [] ? null : [...array_values($grants), ...$added];
        };
        DB::table('team_user')->where('team_id', $teamId)->whereNotNull('access')->get(['id', 'access'])
            ->each(function (object $row) use ($copy): void {
                $grants = $copy($row->access);
                if ($grants !== null) {
                    DB::table('team_user')->where('id', $row->id)->update(['access' => json_encode($grants)]);
                }
            });
        PersonalAccessToken::query()->where('team_id', $teamId)->whereNotNull('scopes')->get()
            ->each(function (PersonalAccessToken $token) use ($copy): void {
                $grants = $copy($token->scopes);
                if ($grants !== null) {
                    $token->forceFill(['scopes' => $grants])->save();
                }
            });
    }

    /**
     * The v4 sticky sessions (decision 0051). A value that the cluster refuses falls back to its default.
     *
     * @return array{is_sticky_session_enabled: bool, sticky_session_cookie_name: ?string, sticky_session_max_age: ?int}
     */
    private static function stickySessions(Application $application): array
    {
        $cookieName = (string) $application->sticky_session_cookie_name;
        $maxAge = $application->sticky_session_max_age;

        return [
            'is_sticky_session_enabled' => (bool) $application->is_sticky_session_enabled,
            'sticky_session_cookie_name' => preg_match(Application::STICKY_SESSION_COOKIE_NAME_PATTERN, $cookieName) === 1 ? $cookieName : null,
            'sticky_session_max_age' => $maxAge !== null && (int) $maxAge >= Application::MIN_STICKY_SESSION_MAX_AGE && (int) $maxAge <= Application::MAX_STICKY_SESSION_MAX_AGE ? (int) $maxAge : null,
        ];
    }

    /**
     * The v4 maintenance mode (decision 0052). A page over the cluster limit falls back to the default page.
     *
     * @return array{is_maintenance_enabled: bool, maintenance_page: ?string}
     */
    private static function maintenance(Application $application): array
    {
        $page = (string) $application->maintenance_page;

        return [
            'is_maintenance_enabled' => (bool) $application->is_maintenance_enabled,
            'maintenance_page' => $page !== '' && strlen($page) <= NodeWorkload::MAINTENANCE_PAGE_MAX_BYTES && mb_check_encoding($page, 'UTF-8') ? $page : null,
        ];
    }

    /** The settings that the cluster actions check: container options, GPU, deploy commands, files, and proxy options. */
    private static function applyApplicationOptions(Application $application, NodeWorkload $workload, User $user): void
    {
        $settings = $application->settings;
        UpdateNodeWorkloadRuntimeOptions::run($workload, array_filter([
            'custom_docker_run_options' => $application->custom_docker_run_options,
            'custom_labels' => self::customLabels($application),
            'is_gpu_enabled' => (bool) ($settings?->is_gpu_enabled ?? false),
            'gpu_count' => $settings?->is_gpu_enabled ? $settings->gpu_count : null,
            'gpu_device_ids' => $settings?->is_gpu_enabled ? $settings->gpu_device_ids : null,
            'pre_deployment_command' => $application->pre_deployment_command,
            'post_deployment_command' => $application->post_deployment_command,
        ], fn ($value): bool => $value !== null && $value !== ''), $user);

        $files = $application->fileStorages()->where('is_directory', false)->where('is_host_file', false)->get()
            ->filter(fn (LocalFileVolume $file): bool => filled($file->mount_path))
            ->map(fn (LocalFileVolume $file): array => array_filter(['path' => (string) $file->mount_path, 'content' => (string) $file->content, 'mode' => filled($file->chmod) ? (string) $file->chmod : null]))
            ->values()
            ->all();
        if ($files !== []) {
            $workload->update(['file_mounts' => $files]);
        }

        $proxy = [];
        if ($application->is_http_basic_auth_enabled && filled($application->http_basic_auth_username) && filled($application->http_basic_auth_password)) {
            $proxy += ['is_http_basic_auth_enabled' => true, 'http_basic_auth_username' => $application->http_basic_auth_username, 'http_basic_auth_password' => $application->http_basic_auth_password];
        }
        if (filled($application->ip_allowlist)) {
            $proxy['ingress_allowed_ips'] = (string) $application->ip_allowlist;
        }
        if ($proxy !== []) {
            UpdateNodeWorkloadProxyOptions::apply($workload, UpdateNodeWorkloadProxyOptions::validated($workload, $proxy, $user));
        }
    }

    private static function applyDatabaseOptions(Model $database, NodeWorkload $workload, User $user): void
    {
        if ($database->enable_ssl ?? false) {
            UpdateNodeDatabaseSsl::run($workload, array_filter(['enable_ssl' => true, 'ssl_mode' => $database->ssl_mode ?? null]));
        }
        ScheduledDatabaseBackup::query()
            ->where('database_type', $database->getMorphClass())
            ->where('database_id', $database->id)
            ->where('save_s3', true)
            ->whereNotNull('s3_storage_id')
            ->get()
            ->each(function (ScheduledDatabaseBackup $backup) use ($workload, $user): void {
                $backups = app(ManageNodeDatabaseBackups::class);
                $copy = $backups->createSchedule($workload, (string) $backup->frequency, $backup->s3, $user);
                try {
                    $backups->updateSchedule($workload, $copy, [
                        'frequency' => (string) $backup->frequency,
                        'enabled' => (bool) $backup->enabled,
                        'databases_to_backup' => $copy->databases_to_backup === null ? null : ($backup->databases_to_backup ?: $copy->databases_to_backup),
                        'dump_all' => (bool) $backup->dump_all,
                        's3_storage' => $backup->s3,
                        'database_backup_retention_amount_s3' => (int) $backup->database_backup_retention_amount_s3,
                        'database_backup_retention_days_s3' => (int) $backup->database_backup_retention_days_s3,
                        'database_backup_retention_max_storage_s3' => $backup->database_backup_retention_max_storage_s3 ?? 0,
                        'timeout' => (int) ($backup->timeout ?? 3600),
                        'missing_backup_notification_days' => (int) ($backup->missing_backup_notification_days ?? 0),
                    ], $user);
                } catch (ValidationException) {
                    // A v4 value that the cluster refuses keeps the defaults of the new schedule.
                }
            });
    }

    /** Copies the container labels that the user edited in v4, without the proxy and Coolify labels. */
    private static function customLabels(Application $application): ?string
    {
        if ($application->settings?->is_container_label_readonly_enabled !== false || blank($application->custom_labels)) {
            return null;
        }
        $labels = collect(preg_split('/\r\n|\r|\n/', (string) (decodeBase64EncodedLabels($application->custom_labels) ?? $application->custom_labels)))
            ->map(fn (string $line): string => trim($line))
            ->filter(function (string $line): bool {
                $key = strtolower(trim(Str::before($line, '=')));

                return $line !== '' && str_contains($line, '=') && ! str_starts_with($key, 'traefik.') && ! str_starts_with($key, 'caddy')
                    && ! collect(NodeRuntimeOptions::RESERVED_LABEL_PREFIXES)->contains(fn (string $prefix): bool => str_starts_with($key, $prefix));
            })
            ->implode("\n");
        try {
            NodeRuntimeOptions::parseLabels($labels);
        } catch (RuntimeException) {
            return null;
        }

        return $labels !== '' ? $labels : null;
    }
}
