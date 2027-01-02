<?php

namespace Tests\Support;

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\ApplicationSetting;
use App\Models\CloudProviderToken;
use App\Models\DnsProviderZone;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\GitlabApp;
use App\Models\ImageScanIgnore;
use App\Models\ImageScanPolicy;
use App\Models\IntegrationToken;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ManagedDnsRecord;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ResourceLink;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\SharedEnvironmentVariable;
use App\Models\SslCertificate;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDocker;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Models\SwarmDocker;
use App\Models\Tag;
use App\Models\Team;
use App\Services\ServerTransfer\ServerTransferCoverage;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Facades\Storage;

/**
 * A server with one record of every model that a transfer moves. ServerTransferCoverageTest checks that no model is
 * missing. LaravelGoServerTransferTest moves the same server with Go.
 */
final class ServerTransferFixture
{
    /**
     * Saves a record without model events. Required columns that $attributes leaves out get a dummy value.
     *
     * @param  class-string<Model>  $modelClass
     * @param  array<string, mixed>  $attributes
     */
    public static function record(string $modelClass, array $attributes = []): Model
    {
        $model = new $modelClass;
        foreach (Schema::getColumns($model->getTable()) as $column) {
            $name = $column['name'];
            if (array_key_exists($name, $attributes) || $column['nullable'] || $column['default'] !== null || $name === 'id' || $column['auto_increment']) {
                continue;
            }
            // The SQLite test schema reports dates as text, so the model casts decide first.
            $type = strtolower($column['type_name']);
            $attributes[$name] = match (true) {
                $name === 'uuid' => new_public_id(),
                $model->hasCast($name, ['date', 'datetime', 'immutable_date', 'immutable_datetime', 'timestamp']) => now(),
                $model->hasCast($name, ['bool', 'boolean']) || str_contains($type, 'bool') => false,
                $model->hasCast($name, ['array', 'json', 'collection', 'object']) || str_contains($type, 'json') => [],
                str_contains($type, 'int') => 1,
                default => 'coverage_'.$name,
            };
        }

        return $modelClass::withoutEvents(function () use ($model, $attributes) {
            $model->forceFill($attributes)->save();

            return $model;
        });
    }

    public static function seed(): Server
    {
        $team = Team::factory()->create();
        $teamId = ['team_id' => $team->id];
        $privateKey = PrivateKey::factory()->create($teamId);
        $deployKey = PrivateKey::factory()->create([...$teamId, 'private_key' => generateSSHKey('ed25519')['private']]);
        $token = CloudProviderToken::factory()->create($teamId);
        $server = Server::factory()->create([...$teamId, 'private_key_id' => $privateKey->id, 'cloud_provider_token_id' => $token->id, 'ip' => '10.88.0.10']);
        $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
        self::record(SwarmDocker::class, ['server_id' => $server->id]);
        self::record(SslCertificate::class, ['server_id' => $server->id]);

        $project = Project::factory()->create($teamId);
        Storage::disk('images')->put("project-icons/{$project->uuid}/icon.jpg", "\xFF\xD8\xFF\xE0\x00\x10JFIF\x00coverage");
        $project->forceFill(['icon_path' => "project-icons/{$project->uuid}/icon.jpg", 'icon_storage_type' => 'local'])->saveQuietly();
        $environment = $project->environments()->first() ?? Environment::factory()->create(['project_id' => $project->id]);
        $onDestination = ['environment_id' => $environment->id, 'destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass()];

        $githubApp = self::record(GithubApp::class, [...$teamId, 'is_system_wide' => false, 'private_key_id' => $deployKey->id]);
        $gitlabApp = self::record(GitlabApp::class, [...$teamId, 'is_system_wide' => false]);
        $application = Application::factory()->create([...$onDestination, 'source_type' => GithubApp::class, 'source_id' => $githubApp->id, 'private_key_id' => $deployKey->id]);
        Application::factory()->create([...$onDestination, 'source_type' => GitlabApp::class, 'source_id' => $gitlabApp->id]);
        $giteaApp = self::record(GiteaApp::class, [...$teamId, 'is_system_wide' => false]);
        Application::factory()->create([...$onDestination, 'source_type' => GiteaApp::class, 'source_id' => $giteaApp->id]);
        $preview = self::record(ApplicationPreview::class, ['application_id' => $application->id]);

        $s3 = self::record(S3Storage::class, $teamId);
        $service = Service::factory()->create([...$onDestination, 'server_id' => $server->id]);
        self::record(ResourceLink::class, [
            'environment_id' => $environment->id,
            'source_type' => $application->getMorphClass(), 'source_id' => $application->id,
            'target_type' => $service->getMorphClass(), 'target_id' => $service->id,
        ]);
        self::record(ImageScanPolicy::class, ['scope_type' => $server->getMorphClass(), 'scope_id' => $server->id, 'gate_mode' => 'strict', 'on_scan_error' => 'block', 'count_medium' => true]);
        self::record(ImageScanPolicy::class, ['scope_type' => $application->getMorphClass(), 'scope_id' => $application->id, 'gate_mode' => 'on']);
        self::record(ImageScanIgnore::class, [...$teamId, 'resource_type' => $application->getMorphClass(), 'resource_id' => $application->id, 'vulnerability_id' => 'CVE-2024-1', 'package' => 'openssl', 'expires_at' => now()->addYear()]);
        self::record(GithubRunnerConfig::class, ['server_id' => $server->id, 'github_app_id' => $githubApp->id, 'labels' => ['coverage']]);
        self::record(ServiceApplication::class, ['service_id' => $service->id]);
        self::record(ServiceDatabase::class, ['service_id' => $service->id]);
        $applicationDatabase = self::record(ServiceDatabase::class, ['application_id' => $application->id, 'image' => 'postgres:16']);

        $databases = collect(ServerTransferCoverage::TRANSFERRED)->keys()
            ->filter(fn (string $class) => str_starts_with(class_basename($class), 'Standalone') && ! in_array($class, [StandaloneDocker::class], true))
            ->map(fn (string $class) => self::record($class, $onDestination));

        $volume = self::record(LocalPersistentVolume::class, ['resource_type' => $application->getMorphClass(), 'resource_id' => $application->id]);
        self::record(LocalFileVolume::class, ['resource_type' => $application->getMorphClass(), 'resource_id' => $application->id]);
        self::record(ScheduledVolumeBackup::class, [...$teamId, 'backupable_type' => $volume->getMorphClass(), 'backupable_id' => $volume->id, 's3_storage_id' => $s3->id]);
        self::record(ScheduledTask::class, [...$teamId, 'application_id' => $application->id]);
        self::record(ScheduledTask::class, [...$teamId, 'service_id' => $service->id]);
        self::record(ScheduledDatabaseBackup::class, [...$teamId, 'database_type' => $databases->first()->getMorphClass(), 'database_id' => $databases->first()->id, 's3_storage_id' => $s3->id]);
        self::record(ScheduledDatabaseBackup::class, [...$teamId, 'database_type' => $applicationDatabase->getMorphClass(), 'database_id' => $applicationDatabase->id, 's3_storage_id' => $s3->id]);

        $tag = self::record(Tag::class, $teamId);
        foreach ([$application, $databases->first(), $service] as $tagged) {
            $tagged->tags()->attach($tag->id);
        }

        foreach ([$application, $preview->application, $databases->first(), $service] as $resource) {
            self::record(EnvironmentVariable::class, ['resourceable_type' => $resource->getMorphClass(), 'resourceable_id' => $resource->id, 'key' => 'COVERAGE_'.fake()->unique()->numberBetween(), 'value' => '{{team.COVERAGE_TEAM}}']);
        }
        self::record(EnvironmentVariable::class, ['resourceable_type' => $application->getMorphClass(), 'resourceable_id' => $application->id, 'key' => 'COVERAGE_PREVIEW', 'value' => 'x', 'is_preview' => true]);
        self::record(SharedEnvironmentVariable::class, [...$teamId, 'type' => 'team', 'key' => 'COVERAGE_TEAM']);
        self::record(SharedEnvironmentVariable::class, [...$teamId, 'type' => 'server', 'server_id' => $server->id]);
        self::record(SharedEnvironmentVariable::class, [...$teamId, 'type' => 'project', 'project_id' => $project->id]);
        self::record(SharedEnvironmentVariable::class, [...$teamId, 'type' => 'environment', 'environment_id' => $environment->id]);

        $cloudflareToken = IntegrationToken::factory()->create([...$teamId, 'provider' => 'cloudflare', 'capabilities' => ['dns', 'tunnel'], 'metadata' => ['automatic_dns' => true]]);
        $secretsToken = IntegrationToken::factory()->create([...$teamId, 'provider' => 'infisical', 'capabilities' => ['secrets'], 'metadata' => ['client_id' => 'coverage']]);
        $secretsToken->syncEnvironmentAccess([$environment->uuid]);
        $zone = DnsProviderZone::factory()->create(['integration_token_id' => $cloudflareToken->id]);
        ManagedDnsRecord::factory()->owned()->create(['dns_provider_zone_id' => $zone->id])->addReference($application);
        $application->secretManagerLink()->create(['integration_token_id' => $secretsToken->id, 'settings' => ['project_id' => 'coverage', 'environment' => 'prod']]);
        $server->settings->forceFill(['cloudflare_tunnel_integration_token_id' => $cloudflareToken->id])->saveQuietly();

        return $server;
    }

    /**
     * Gives every column of every transferred record a value that differs from its default.
     */
    public static function fuzz(): void
    {
        $keep = [
            Server::class => ['ip', 'port', 'user', 'name'],
            PrivateKey::class => ['private_key', 'fingerprint'],
            GithubApp::class => ['is_system_wide'],
            GitlabApp::class => ['is_system_wide'],
            GiteaApp::class => ['is_system_wide'],
            EnvironmentVariable::class => ['key', 'value', 'is_preview'],
            SharedEnvironmentVariable::class => ['key', 'type'],
            Environment::class => ['canvas_positions'],
            IntegrationToken::class => ['restrict_to_environments'],
        ];
        $values = [
            Server::class => ['proxy' => ['type' => 'TRAEFIK', 'status' => 'running', 'redirect_enabled' => false, 'redirect_url' => 'https://fuzz.example.test', 'unknown_host_status' => 404]],
            // The import accepts only valid host key lines and cron expressions.
            ServerSetting::class => ['ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKgKlP9E2JBLjQ8DDxZUaI5vOJlvo8Uv06UAyqDbyC2I', 'docker_cleanup_frequency' => '0 5 * * *', 'server_disk_usage_check_frequency' => '0 6 * * *', 'patch_check_frequency' => '0 7 * * 1',
                'wildcard_domain' => 'https://fuzz.example.test', 'public_ipv4' => '203.0.113.7', 'public_ipv6' => '2001:db8::7', 'server_timezone' => 'Europe/Budapest', 'traffic_ip_mode' => 'off',
                'logdrain_type' => 'axiom', 'logdrain_config' => ['axiom' => ['dataset_name' => 'fuzz-logs', 'api_key' => 'fuzz-key']]],
            Application::class => ['fqdn' => 'https://fuzz-a.example.test,https://fuzz-b.example.test', 'domain_port_overrides' => null, 'noindex_domains' => ['https://fuzz-b.example.test'], 'http_basic_auth_bcrypt_cost' => 11, 'http_basic_auth_argon2id_memory_cost' => 16384, 'http_basic_auth_argon2id_time_cost' => 3,
                // Go checks the values of an application like the API does.
                'git_repository' => 'https://git.example.test/fuzz/app.git', 'git_branch' => 'fuzz-branch', 'git_commit_sha' => 'fuzz-commit', 'build_pack' => 'dockerfile', 'ports_exposes' => '3000,3001', 'ports_mappings' => '13000:3000',
                'base_directory' => '/fuzz', 'publish_directory' => '/fuzz/dist', 'dockerfile_location' => '/fuzz.Dockerfile', 'docker_compose_location' => '/fuzz.yaml', 'dockerfile_target_build' => 'fuzz',
                'docker_registry_image_name' => 'ghcr.io/fuzz/app', 'docker_registry_image_tag' => 'fuzz-1', 'static_image' => 'nginx:alpine', 'redirect' => 'www', 'ip_allowlist' => '203.0.113.0/24', 'custom_docker_run_options' => '--cap-add=NET_ADMIN', 'custom_docker_build_options' => '--pull', 'sticky_session_cookie_name' => 'fuzz_session', 'sticky_session_max_age' => 3600,
                'health_check_type' => 'cmd', 'health_check_command' => 'curl -f http://localhost', 'health_check_path' => '/fuzz', 'health_check_port' => '3000', 'health_check_host' => 'fuzz.example.test', 'health_check_method' => 'HEAD', 'health_check_scheme' => 'https', 'health_check_return_code' => 204,
                'limits_cpus' => '1.5', 'limits_cpuset' => '0-1', 'limits_memory' => '512m', 'limits_memory_swap' => '1g', 'limits_memory_reservation' => '256m', 'http_basic_auth_hash_algorithm' => 'argon2id',
                'docker_compose_raw' => "services:\n  fuzz-raw:\n    image: 'nginx:1'\n", 'docker_compose' => "services:\n  fuzz:\n    image: 'nginx:1'\n"],
            ApplicationSetting::class => ['gpu_count' => '2', 'gpu_options' => 'fuzz=1', 'traefik_certificate_resolver' => 'fuzz-resolver', 'custom_internal_name' => 'fuzz-app', 'custom_container_name_prefix' => 'fuzz-prefix', 'stop_grace_period' => 33, 'docker_images_to_keep' => 5],
            Service::class => ['docker_compose_raw' => "services:\n  fuzz:\n    image: 'nginx:1'\n", 'docker_compose' => "services:\n  fuzz-parsed:\n    image: 'nginx:1'\n"],
            ApplicationPreview::class => ['fqdn' => 'https://pr-fuzz.example.test', 'domain_port_overrides' => null],
            // A part with a domain never has a removed domain.
            ServiceApplication::class => ['fqdn' => 'https://fuzz-service.example.test', 'domain_port_overrides' => null, 'noindex_domains' => [], 'is_domain_removed' => false],
            GithubRunnerConfig::class => ['labels' => ['fuzz-label'], 'max_runners' => 5, 'runner_image' => 'ghcr.io/fuzz/runner:2', 'cpu_limit' => '1.5', 'memory_limit' => '2g', 'capacity_wait_timeout' => 33, 'idle_timeout' => 44, 'job_timeout' => 55],
            LocalFileVolume::class => ['fs_path' => '/data/coolify/applications/fuzz/app.conf', 'mount_path' => '/etc/fuzz/app.conf', 'chown' => '1000:1000', 'chmod' => '0640'],
            // The import validates these values like the API does.
            GithubApp::class => ['html_url' => 'https://github.fuzz.example.test', 'api_url' => 'https://api.github.fuzz.example.test'],
            GitlabApp::class => ['html_url' => 'https://gitlab.fuzz.example.test', 'api_url' => 'https://gitlab.fuzz.example.test/api/v4'],
            GiteaApp::class => ['html_url' => 'https://gitea.fuzz.example.test', 'api_url' => 'https://gitea.fuzz.example.test/api/v1'],
            // The import accepts only plain host names and IPs as certificate names.
            SslCertificate::class => ['common_name' => 'fuzz-db', 'subject_alternative_names' => ['DNS:fuzz-db.example.test', 'IP:10.0.0.9']],
            // The import accepts only public endpoints and valid bucket names, as the API does.
            S3Storage::class => ['type' => 's3', 'endpoint' => 'https://93.184.216.34', 'bucket' => 'fuzz-bucket'],
            ScheduledTask::class => ['frequency' => '*/7 * * * *'],
            ScheduledDatabaseBackup::class => ['frequency' => '0 3 * * *'],
            ScheduledVolumeBackup::class => ['frequency' => '0 4 * * *'],
            StandalonePostgresql::class => ['postgres_user' => 'fuzz_user', 'postgres_db' => 'fuzz_db', 'init_scripts' => [['index' => 0, 'filename' => 'fuzz.sql', 'content' => 'select 1']], 'ports_mappings' => '15432:5432', 'public_port' => 15432],
            StandaloneMongodb::class => ['mongo_initdb_root_username' => 'fuzz_user', 'mongo_initdb_database' => 'fuzz_db', 'ports_mappings' => '17017:27017', 'public_port' => 17017],
            StandaloneMysql::class => ['mysql_user' => 'fuzz_user', 'mysql_database' => 'fuzz_db', 'ports_mappings' => '13306:3306', 'public_port' => 13306],
            StandaloneMariadb::class => ['mariadb_user' => 'fuzz_user', 'mariadb_database' => 'fuzz_db', 'ports_mappings' => '13307:3306', 'public_port' => 13307],
            StandaloneClickhouse::class => ['clickhouse_admin_user' => 'fuzz_user', 'ports_mappings' => '18123:8123', 'public_port' => 18123],
            StandaloneInfluxdb::class => ['influxdb_admin_user' => 'fuzz_user', 'influxdb_org' => 'fuzz_org', 'influxdb_bucket' => 'fuzz_bucket', 'ports_mappings' => '18086:8086', 'public_port' => 18086],
            StandaloneRedis::class => ['ports_mappings' => '16379:6379', 'public_port' => 16379],
            StandaloneKeydb::class => ['ports_mappings' => '16380:6379', 'public_port' => 16380],
            StandaloneDragonfly::class => ['ports_mappings' => '16381:6379', 'public_port' => 16381],
            StandaloneSqlite::class => ['sqlite_databases' => 'fuzz.db'],
        ];
        $limits = ['image' => 'fuzz/image:1', 'limits_cpus' => '1.5', 'limits_cpuset' => '0-1'];
        foreach (array_keys(ServerTransferCoverage::TRANSFERRED) as $class) {
            if (str_starts_with(class_basename($class), 'Standalone') && $class !== StandaloneDocker::class) {
                $values[$class] = [...$limits, ...$values[$class] ?? []];
            }
            $class::query()->withoutGlobalScopes()->get()
                // Coolify sets the predefined server variables itself.
                ->reject(fn (Model $record) => $record instanceof SharedEnvironmentVariable && str_starts_with($record->key, 'COOLIFY_'))
                ->each(fn (Model $record) => ServerTransferFuzzer::fill($record, $keep[$class] ?? [], $values[$class] ?? []));
        }
        $s3 = S3Storage::query()->firstOrFail();
        ScheduledDatabaseBackup::query()->get()->each(fn (ScheduledDatabaseBackup $backup) => $backup->s3Storages()->attach($s3->id));
        ScheduledVolumeBackup::query()->firstOrFail()->s3Storages()->attach($s3->id);
        // Coolify sets is_shared when it saves a variable.
        EnvironmentVariable::query()->get()->each(fn (EnvironmentVariable $variable) => $variable->forceFill(['is_shared' => $variable->is_shared])->saveQuietly());
    }

    /**
     * Every key that the records at these bundle paths contain, also the keys of their `attributes` object.
     * A record with a `model` key counts only for that model.
     *
     * @param  array<string, mixed>  $bundle
     * @param  list<string>  $paths
     * @return array{keys: list<string>, records: int}
     */
    public static function bundleKeys(array $bundle, array $paths, string $modelClass): array
    {
        $records = collect($paths)
            ->flatMap(function (string $path) use ($bundle) {
                $found = data_get($bundle, $path);

                // A path to one record returns the record itself; a path with `*` returns a list of records.
                return is_array($found) && ! array_is_list($found) ? [$found] : Arr::wrap($found);
            })
            ->filter(fn ($record) => is_array($record) && ! array_is_list($record))
            ->filter(fn (array $record) => ! isset($record['model']) || $record['model'] === $modelClass);

        $keys = $records->flatMap(fn (array $record) => [...array_keys($record), ...array_keys((array) ($record['attributes'] ?? []))]);

        return ['keys' => $keys->unique()->values()->all(), 'records' => $records->count()];
    }
}
