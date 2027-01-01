<?php

use App\Actions\Server\DeleteServer;
use App\Jobs\DeleteResourceJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\CloudProviderToken;
use App\Models\DnsProviderZone;
use App\Models\Environment;
use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\GithubRunnerExecution;
use App\Models\ImageScan;
use App\Models\ImageScanPolicy;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ManagedDnsRecord;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\SwarmDocker;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\DB;

$delete = fn (string $model, int $id, array $options = []): array => ['resource' => ['model' => $model, 'id' => $id], ...$options];
$everything = ['deleteBackups' => true];
$fromCoolifyOnly = ['deleteFromCoolifyOnly' => true];
$nothing = ['deleteVolumes' => false, 'deleteConnectedNetworks' => false, 'deleteConfigurations' => false, 'dockerCleanup' => false];
$container = fn (string $id, string $name, string $labels = ''): string => json_encode(['ID' => $id, 'Names' => $name, 'Labels' => $labels])."\n";
$containers = ['match' => 'docker ps -a --filter \'label=coolify.applicationUuid=', 'stdout' => $container('a1', 'shop-1', 'coolify.pullRequestId=0').$container('c3', 'shop-pr-7', 'coolify.pullRequestId=7')];
$refused = ['stderr' => 'Error response from daemon: permission denied', 'exit_code' => 1];
$inUse = ['stderr' => 'Error response from daemon: remove data: volume is in use', 'exit_code' => 1];
$unreachable = ['match' => '', 'stderr' => 'ssh: connect to host 192.0.2.10 port 22: Connection refused', 'exit_code' => 255];
$ssh = fn (array $result): string => json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES);
// Go signs the same request without the additional headers of the AWS SDK.
$unsigned = function (array $result): array {
    foreach ($result['outside']['http'] as &$request) {
        if (! str_contains($request['url'], 's3.example.com')) {
            continue;
        }
        $request['headers'] = array_diff_key($request['headers'] ?? [], array_flip(['amz-sdk-invocation-id', 'amz-sdk-request', 'authorization', 'user-agent', 'x-amz-date', 'x-amz-user-agent']));
    }

    return $result;
};
$gone = fn (string $table, int $id) => fn (array $result) => expect($result['rows'][$table]['removed'])->toContain($id);
$maintained = fn (string $proxy): Closure => function () use ($proxy): void {
    DB::table('servers')->update(['proxy' => json_encode(['type' => $proxy, 'status' => 'running'])]);
    DB::table('applications')->update(['is_maintenance_enabled' => true]);
    DB::table('services')->update(['is_maintenance_enabled' => true]);
};
// An intended difference: after Go cancelled the deployments of a deleted application, it also starts the deployment of
// another application that waits on the Coolify host. PHP leaves out the server with the ID 0. So no other application
// waits there in the cases for both runtimes, and 'starts the deployment that waits on the Coolify host' shows the difference.
$alone = fn (int $application, ?Closure $before = null): Closure => function () use ($application, $before): void {
    DB::table('application_deployment_queues')->where('status', 'queued')->where('server_id', 0)->where('application_id', '<>', (string) $application)->delete();
    if ($before) {
        $before();
    }
};
// An intended difference: Go tells the team that the configuration folder stays, because the UUID is not valid. PHP tells nobody.
$untold = function (array $result) use ($unsigned): array {
    $result['queued'] = array_values(array_filter($result['queued'], fn (array $job): bool => ! str_contains(json_encode($job), 'The configuration folder was not deleted, because the UUID of the resource is not valid.')));

    return $unsigned($result);
};
$trashed = fn (int $id): Closure => fn () => DB::table('servers')->where('id', $id)->update(['deleted_at' => now()]);
$databases = [
    'StandalonePostgresql' => ['standalone_postgresqls', ['postgres_password' => 'a']],
    'StandaloneRedis' => ['standalone_redis', ['image' => 'redis:7']],
    'StandaloneMongodb' => ['standalone_mongodbs', ['mongo_initdb_root_password' => 'a']],
    'StandaloneMysql' => ['standalone_mysqls', ['mysql_root_password' => 'a', 'mysql_password' => 'b']],
    'StandaloneMariadb' => ['standalone_mariadbs', ['mariadb_root_password' => 'a', 'mariadb_password' => 'b']],
    'StandaloneKeydb' => ['standalone_keydbs', ['keydb_password' => 'a']],
    'StandaloneDragonfly' => ['standalone_dragonflies', ['dragonfly_password' => 'a']],
    'StandaloneClickhouse' => ['standalone_clickhouses', ['clickhouse_admin_password' => 'a']],
    'StandaloneInfluxdb' => ['standalone_influxdbs', ['influxdb_admin_password' => 'a', 'influxdb_admin_token' => 'b']],
    'StandaloneSqlite' => ['standalone_sqlites', ['image' => 'keinos/sqlite3']],
];

return [
    'seed' => function () use ($databases) {
        InstanceSettings::forceCreate(['id' => 0]);
        $team = Team::factory()->create(['id' => 0]);
        foreach ([$team, Team::factory()->create(['id' => 1])] as $owner) {
            $owner->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/team']);
        }
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => 0])->id]);
        // Server 1 has a sudo user and Docker 28. Server 2 is not usable. Server 3 is a swarm manager.
        foreach ([0 => 'root', 1 => 'deploy', 2 => 'root', 3 => 'root'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server-$id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        DB::table('server_settings')->where('server_id', 1)->update(['docker_version' => '28.0.1']);
        DB::table('server_settings')->where('server_id', 2)->update(['is_usable' => false]);
        DB::table('server_settings')->where('server_id', 3)->update(['is_swarm_manager' => true]);
        $docker = fn (int $server): int => StandaloneDocker::where('server_id', $server)->value('id');
        $place = fn (int $server): array => ['environment_id' => $environment->id, 'destination_id' => $docker($server), 'destination_type' => StandaloneDocker::class];
        $tag = Tag::create(['name' => 'shop', 'team_id' => 0]);
        $user = User::factory()->create(['id' => 0]);
        $s3 = S3Storage::forceCreate(['id' => 1, 'uuid' => 's3-1', 'name' => 'backups', 'region' => 'eu-central-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'bucket', 'endpoint' => 'http://s3.example.com', 'team_id' => 0, 'is_usable' => true]);
        $zone = DnsProviderZone::factory()->create(['integration_token_id' => IntegrationToken::factory()->create(['team_id' => 0])->id]);

        // What each resource can have: storages, variables, a tag, a star, scans, and backups on the server and on S3.
        $storage = fn (Model $owner, string $name, array $more = []) => LocalPersistentVolume::create(['name' => $name, 'mount_path' => "/$name", 'resource_id' => $owner->id, 'resource_type' => $owner::class, ...$more]);
        $file = fn (Model $owner, string $path, array $more = []) => LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate(['uuid' => "file-{$owner->uuid}-".md5($path), 'fs_path' => $path, 'mount_path' => $path, 'content' => 'x', 'resource_id' => $owner->id, 'resource_type' => $owner::class, ...$more]));
        $backup = function (Model $owner, string $kind, array $columns) use ($s3): void {
            $id = DB::table("scheduled_{$kind}_backups")->insertGetId(['uuid' => "backup-$kind-{$owner->uuid}", 'team_id' => 0, 'frequency' => 'daily', 'enabled' => true, 'created_at' => now(), 'updated_at' => now(), ...$columns]);
            foreach ([['one', false], ['two', false], ['old', true]] as [$name, $removed]) {
                $execution = DB::table("scheduled_{$kind}_backup_executions")->insertGetId(['uuid' => "$name-$kind-{$owner->uuid}", "scheduled_{$kind}_backup_id" => $id, 'status' => 'success',
                    'filename' => "/data/coolify/backups/$kind/{$owner->uuid}/it's $name.tar", 'local_storage_deleted' => $removed, 's3_uploaded' => $name === 'one' ? true : null, 'created_at' => now()->subDays(strlen($name) + ord($name)), 'updated_at' => now()]);
                if ($name === 'one') {
                    DB::table("{$kind}_backup_s3_replicas")->insert(['execution_id' => $execution, 's3_storage_id' => $s3->id, 's3_uploaded' => true, 'created_at' => now(), 'updated_at' => now()]);
                }
            }
        };
        $common = function (Model $owner) use ($tag, $user): void {
            DB::table('environment_variables')->insert(['uuid' => "env-{$owner->uuid}", 'key' => 'A', 'resourceable_type' => $owner::class, 'resourceable_id' => $owner->id, 'created_at' => now(), 'updated_at' => now()]);
            DB::table('taggables')->insert(['tag_id' => $tag->id, 'taggable_id' => $owner->id, 'taggable_type' => $owner::class]);
            DB::table('stars')->insert(['user_id' => $user->id, 'starrable_type' => $owner::class, 'starrable_id' => $owner->id, 'created_at' => now(), 'updated_at' => now()]);
        };
        $scan = function (Model $owner): void {
            ImageScan::factory()->create(['uuid' => "scan-{$owner->uuid}", 'server_id' => 0, 'image_id' => "sha256:{$owner->uuid}", 'resource_type' => $owner::class, 'resource_id' => $owner->id]);
            ImageScanPolicy::factory()->create(['scope_type' => $owner::class, 'scope_id' => $owner->id]);
        };
        $dns = fn (Model $owner) => DB::table('managed_dns_record_references')->insert([
            'managed_dns_record_id' => ManagedDnsRecord::factory()->create(['dns_provider_zone_id' => $zone->id])->id,
            'resource_type' => $owner::class, 'resource_id' => $owner->id, 'created_at' => now(), 'updated_at' => now(),
        ]);

        foreach ($databases as $model => [$table, $columns]) {
            $class = "App\\Models\\$model";
            $database = $class::forceCreate(['id' => 1, 'uuid' => "$table-1", 'name' => "It's $model", ...($model === 'StandaloneSqlite' ? [] : ['is_public' => true, 'public_port' => 9000]), ...$columns, ...$place(0)]);
            $storage($database, "$table-extra");
            $storage($database, "$table-external", ['is_external' => true]);
            $file($database, "/data/coolify/databases/$table-1/init.sql");
            $common($database);
            $scan($database);
            $backup($database, 'database', ['database_type' => $class, 'database_id' => $database->id]);
            $backup($database, 'volume', ['backupable_type' => LocalPersistentVolume::class, 'backupable_id' => LocalPersistentVolume::where('name', "$table-extra")->value('id')]);
        }
        // Database 2 is on the server with a sudo user, and database 3 on the server that is not usable.
        foreach ([2 => 1, 3 => 2] as $id => $server) {
            StandalonePostgresql::forceCreate(['id' => $id, 'uuid' => "postgres-$id", 'name' => "Postgres $id", 'postgres_password' => 'a', ...$place($server)]);
        }

        foreach ([1 => 0, 2 => 1, 3 => 2] as $id => $server) {
            $service = Service::factory()->create(['id' => $id, 'uuid' => "service-$id", 'name' => "Service $id", 'server_id' => $server, ...$place($server)]);
            $web = ServiceApplication::forceCreate(['service_id' => $id, 'uuid' => "service-$id-web", 'name' => 'web', 'status' => 'running']);
            $data = ServiceDatabase::forceCreate(['service_id' => $id, 'uuid' => "service-$id-db", 'name' => 'db', 'status' => 'running']);
            $storage($web, "service-$id-web-data");
            $storage($data, "service-$id-db-data");
            $storage($data, "service-$id-shared", ['is_external' => true]);
            $file($web, "/data/coolify/services/service-$id/web.conf");
            $common($service);
            $scan($web);
            $scan($data);
            $dns($web);
            $backup($data, 'database', ['database_type' => ServiceDatabase::class, 'database_id' => $data->id]);
            $backup($web, 'volume', ['backupable_type' => LocalPersistentVolume::class, 'backupable_id' => LocalPersistentVolume::where('name', "service-$id-web-data")->value('id')]);
            $backup($data, 'volume', ['backupable_type' => LocalPersistentVolume::class, 'backupable_id' => LocalPersistentVolume::where('name', "service-$id-db-data")->value('id')]);
            DB::table('scheduled_tasks')->insert(['uuid' => "task-service-$id", 'name' => 'task', 'command' => 'true', 'frequency' => 'daily', 'service_id' => $id, 'team_id' => 0, 'created_at' => now(), 'updated_at' => now()]);
        }

        // Application 3 also runs on server 1, application 4 is on the server that is not usable, and application 5 on a swarm.
        $pool = SwarmDocker::forceCreate(['uuid' => 'swarm-docker', 'name' => 'swarm', 'network' => 'swarm', 'server_id' => 3]);
        $compose = "services:\n  web:\n    image: nginx\n    volumes:\n      - data:/data\n      - other:/other\n      - kept:/kept\nvolumes:\n  data:\n  other:\n    name: application-2_other\n  kept:\n    external: true\n";
        foreach ([1 => ['nixpacks', 0], 2 => ['dockercompose', 1], 3 => ['railpack', 0], 4 => ['nixpacks', 2], 5 => ['nixpacks', 3], 6 => ['dockercompose', 0]] as $id => [$buildPack, $server]) {
            $application = Application::factory()->create(['id' => $id, 'uuid' => "application-$id", 'name' => "Application $id", 'build_pack' => $buildPack, ...$place($server),
                ...($buildPack === 'dockercompose' ? ['docker_compose_raw' => $compose] : []), ...($id === 5 ? ['destination_id' => $pool->id, 'destination_type' => SwarmDocker::class] : [])]);
            $storage($application, "application-$id-data");
            $storage($application, "application-$id-external", ['is_external' => true]);
            $file($application, "/data/coolify/applications/application-$id/app.conf");
            $common($application);
            $scan($application);
            $dns($application);
            $backup($application, 'volume', ['backupable_type' => LocalPersistentVolume::class, 'backupable_id' => LocalPersistentVolume::where('name', "application-$id-data")->value('id')]);
            DB::table('scheduled_tasks')->insert(['uuid' => "task-application-$id", 'name' => 'task', 'command' => 'true', 'frequency' => 'daily', 'application_id' => $id, 'team_id' => 0, 'created_at' => now(), 'updated_at' => now()]);
            foreach ([7, 12] as $pullRequest) {
                $preview = ApplicationPreview::forceCreate(['id' => $id * 100 + $pullRequest, 'uuid' => "preview-$id-$pullRequest", 'application_id' => $id, 'pull_request_id' => $pullRequest, 'pull_request_html_url' => 'https://example.com', 'status' => 'running']);
                $storage($preview, "preview-$id-$pullRequest-data");
                $dns($preview);
            }
            $deployment = fn (string $status, int $pullRequest, int $server, ?int $build = null) => ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate([
                'application_id' => (string) $id, 'deployment_uuid' => "deployment-$id-$status-$pullRequest", 'pull_request_id' => $pullRequest, 'status' => $status, 'server_id' => $server, 'server_name' => "server-$server",
                'application_name' => "Application $id", 'build_server_id' => $build, 'destination_id' => (string) $application->destination_id, 'commit' => 'HEAD', 'logs' => '[]', 'current_process_id' => '4711',
            ]));
            $deployment('finished', 0, $server);
            if ($id < 4) {
                $deployment('in_progress', 0, $server, $id === 3 ? 1 : null);
                $deployment('queued', 7, $server);
            }
        }
        DB::table('additional_destinations')->insert(['application_id' => 3, 'server_id' => 1, 'standalone_docker_id' => $docker(1), 'status' => 'running:healthy']);
        $part = ServiceDatabase::forceCreate(['application_id' => 2, 'uuid' => 'application-2-db', 'name' => 'db', 'status' => 'running']);
        $storage($part, 'application-2-db-data');
        $backup($part, 'database', ['database_type' => ServiceDatabase::class, 'database_id' => $part->id]);
        // Application 1 uses a volume of the SQLite database, and application 6 names another one in its Compose file.
        LocalPersistentVolume::where('name', 'application-1-external')->update(['is_external' => false, 'standalone_sqlite_id' => 1]);

        // Server 1 has GitHub runners, tokens of cloud providers, and records that go with the server.
        DB::table('server_settings')->where('server_id', 1)->update(['is_sentinel_enabled' => true]);
        foreach (['hetzner', 'vultr', 'digitalocean', 'hostinger'] as $provider) {
            CloudProviderToken::forceCreate(['uuid' => "first-$provider", 'team_id' => 0, 'provider' => $provider, 'token' => "first-$provider", 'name' => $provider]);
            CloudProviderToken::forceCreate(['uuid' => "second-$provider", 'team_id' => 0, 'provider' => $provider, 'token' => "second-$provider", 'name' => $provider]);
        }
        $github = GithubApp::forceCreate(['id' => 7, 'uuid' => 'github-app', 'name' => 'shop', 'team_id' => 0, 'private_key_id' => $key->id, 'app_id' => 1234, 'installation_id' => 99, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'administration' => 'write', 'organization' => 'acme']);
        $config = GithubRunnerConfig::forceCreate(['id' => 1, 'uuid' => 'runner-config', 'server_id' => 1, 'github_app_id' => $github->id, 'labels' => ['self-hosted']]);
        foreach (['queued' => null, 'provisioning' => 21, 'idle' => 22, 'running' => 23, 'completed' => 24] as $status => $runner) {
            GithubRunnerExecution::forceCreate(['uuid' => "runner-$status", 'github_app_id' => $github->id, 'github_runner_config_id' => $config->id, 'server_id' => 1, 'status' => $status, 'runner_id' => $runner,
                'trigger_workflow_job_id' => $runner ?? 20, 'runner_name' => "runner-$status", 'repository_full_name' => 'acme/shop', 'labels' => ['self-hosted']]);
        }
        DB::table('stars')->insert(['user_id' => $user->id, 'starrable_type' => Server::class, 'starrable_id' => 1, 'created_at' => now(), 'updated_at' => now()]);
        DB::table('notification_throttles')->insert(['notifiable_type' => Server::class, 'notifiable_id' => 1, 'notification' => 'unreachable', 'sent_at' => now()]);
        ImageScanPolicy::factory()->create(['scope_type' => Server::class, 'scope_id' => 1]);
    },

    'cases' => array_map(fn (array $case): array => ['normalize' => $unsigned, ...$case], [
        ...collect($databases)->flatMap(fn (array $database, string $model): array => [
            "deletes a $model with its volumes and backups" => [
                'job' => DeleteResourceJob::class,
                'args' => $delete($model, 1, $everything),
                'outcome' => 'done',
                'check' => function (array $result) use ($database, $gone, $ssh) {
                    $gone($database[0], 1)($result);
                    expect($ssh($result))->toContain("docker volume rm -f '{$database[0]}-extra'", "/data/coolify/databases/{$database[0]}-1")->not->toContain("{$database[0]}-external")
                        ->and(json_encode($result['outside']['http']))->toContain('DELETE', 's3.example.com');
                },
            ],
        ])->all(),
        'deletes a database with sudo' => ['job' => DeleteResourceJob::class, 'args' => $delete('StandalonePostgresql', 2), 'outcome' => 'done', 'check' => $gone('standalone_postgresqls', 2)],
        'keeps everything on the server that the options keep' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('StandalonePostgresql', 1, $nothing),
            'outcome' => 'done',
            'check' => fn (array $result) => expect($ssh($result))->not->toContain('volume rm')->not->toContain('rm -rf /data/coolify'),
        ],
        'deletes a database only from Coolify' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('StandalonePostgresql', 1, [...$everything, ...$fromCoolifyOnly]),
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['outside'])->toEqual(['ssh' => [], 'http' => []])->and($result['rows']['standalone_postgresqls']['removed'])->toBe([1]),
        ],
        'reports a database on a server that is not usable' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('StandalonePostgresql', 3, $everything),
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('GeneralNotification', 'could not be removed from server'),
        ],
        'deletes a database from Coolify when its server does not respond' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('StandalonePostgresql', 1, $everything),
            'ssh' => [$unreachable],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('could not be removed from server', 'some of its backup files')->and($result['rows']['standalone_postgresqls']['removed'])->toBe([1]),
        ],
        'keeps the volume of a SQLite database that a Compose application uses' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('StandaloneSqlite', 1),
            'before' => fn () => DB::table('applications')->where('id', 6)->update(['docker_compose_raw' => "services: {web: {image: nginx}}\nvolumes:\n  lite:\n    name: standalone_sqlites-extra\n    external: true\n"]),
            'outcome' => 'done',
            'check' => fn (array $result) => expect($ssh($result))->not->toContain("volume rm -f 'standalone_sqlites-extra'"),
        ],
        'keeps the volume of a SQLite database in the trash that a Compose application uses' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('StandaloneSqlite', 1),
            'before' => function (): void {
                DB::table('applications')->where('id', 6)->update(['docker_compose_raw' => "services: {web: {image: nginx}}\nvolumes:\n  lite:\n    name: standalone_sqlites-extra\n    external: true\n"]);
                DB::table('standalone_sqlites')->where('id', 1)->update(['deleted_at' => now()]);
            },
            'runtimes' => ['go'],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($ssh($result))->not->toContain("volume rm -f 'standalone_sqlites-extra'")->and($result['rows']['standalone_sqlites']['removed'])->toBe([1]),
        ],
        'deletes a database again after a partial deletion' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('StandaloneMysql', 1, $everything),
            'before' => function () {
                DB::table('local_persistent_volumes')->where('name', 'standalone_mysqls-extra')->delete();
                DB::table('scheduled_database_backups')->where('uuid', 'backup-database-standalone_mysqls-1')->delete();
                DB::table('standalone_mysqls')->where('id', 1)->update(['deleted_at' => now()]);
            },
            'outcome' => 'done',
            'check' => $gone('standalone_mysqls', 1),
        ],
        'keeps a schedule whose S3 copy cannot be deleted from blocking the deletion' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('StandalonePostgresql', 1, $everything),
            'http' => [['match' => 's3.example.com', 'status' => 403, 'body' => '<Error><Code>AccessDenied</Code></Error>']],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('One or more S3 backup files could not be deleted.'),
        ],
        'keeps the files of a running volume backup' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('StandalonePostgresql', 1, $everything),
            'before' => fn () => DB::table('scheduled_volume_backup_executions')->where('uuid', 'two-volume-standalone_postgresqls-1')->update(['status' => 'running']),
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('Wait for the running storage backup'),
        ],
        'fails for a deleted resource' => ['job' => DeleteResourceJob::class, 'args' => $delete('StandalonePostgresql', 404), 'outcome' => 'failed', 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])->and(array_keys($result['rows']))->toBe(['failed_jobs'])],

        ...array_map(fn (array $case): array => ['job' => DeleteResourceJob::class, 'outcome' => 'done', ...$case], [
            'removes the maintenance route of a service' => ['args' => $delete('Service', 1), 'before' => $maintained('TRAEFIK')],
            'removes the maintenance route of an application on two servers' => ['args' => $delete('Application', 3), 'before' => $alone(3, $maintained('CADDY'))],
            'deletes a service whose maintenance route stays' => ['args' => $delete('Service', 2), 'before' => $maintained('CADDY'), 'ssh' => [['match' => 'error-pages', ...$refused]]],
            'keeps the maintenance route of a service that is deleted only from Coolify' => ['args' => $delete('Service', 1, $fromCoolifyOnly), 'before' => $maintained('TRAEFIK'), 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])],
        ]),
        'deletes a server with resources in maintenance mode' => ['job' => DeleteServer::class, 'args' => ['serverId' => 1], 'before' => function () use ($maintained, $trashed) {
            $maintained('TRAEFIK')();
            $trashed(1)();
        }, 'outcome' => 'done', 'check' => $gone('servers', 1)],
        'deletes a service with its backups' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('Service', 1, $everything),
            'outcome' => 'done',
            'check' => function (array $result) use ($ssh) {
                expect($result['rows']['services']['removed'])->toBe([1])
                    ->and($ssh($result))->toContain('service-1-web-data', 'service-1-db-data', 'service-1-db-proxy', 'rm -rf /data/coolify/services/service-1')->not->toContain('service-1-shared')
                    ->and(json_encode($result['queued']))->toContain('ReleaseManagedDnsRecordsJob');
            },
        ],
        'deletes a service with sudo' => ['job' => DeleteResourceJob::class, 'args' => $delete('Service', 2, $everything), 'outcome' => 'done', 'check' => $gone('services', 2)],
        'deletes a service on a server that is not usable' => ['job' => DeleteResourceJob::class, 'args' => $delete('Service', 3, $everything), 'outcome' => 'done', 'check' => $gone('services', 3)],
        'keeps the volumes, networks and files of a service' => ['job' => DeleteResourceJob::class, 'args' => $delete('Service', 1, $nothing), 'outcome' => 'done', 'check' => fn (array $result) => expect($ssh($result))->not->toContain('volume rm')->not->toContain('rm -rf /data')],
        'deletes a service only from Coolify' => ['job' => DeleteResourceJob::class, 'args' => $delete('Service', 1, $fromCoolifyOnly), 'outcome' => 'done', 'check' => $gone('services', 1)],
        'reports a service volume that is in use' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('Service', 1),
            'ssh' => [['match' => "volume rm -f 'service-1-web-data'", ...$inUse]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($ssh($result))->toContain('service-1-db-data', 'rm -rf /data/coolify/services/service-1')->and(json_encode($result['queued']))->toContain('Could not remove these volumes'),
        ],
        'stops the cleanup of a service when its containers stay' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('Service', 1),
            'ssh' => [['match' => 'container_ids=', ...$refused]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($ssh($result))->not->toContain('volume rm')->and($result['rows']['services']['removed'])->toBe([1]),
        ],

        'deletes an application with its builds, previews and backups' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('Application', 1, $everything),
            'before' => $alone(1),
            'ssh' => [$containers, ['match' => 'name=deployment-1-in_progress', 'stdout' => "deployment-1-in_progress-0\n"]],
            'outcome' => 'done',
            'check' => function (array $result) use ($ssh) {
                expect($result['rows']['applications']['removed'])->toBe([1])
                    ->and($result['rows']['application_deployment_queues']['removed'])->toHaveCount(3)
                    ->and($ssh($result))->toContain('docker rm -f deployment-1-in_progress-0', "'/data/coolify/applications/application-1-pr-12'", "volume rm -f 'application-1-data'")->not->toContain("volume rm -f 'application-1-external'");
            },
        ],
        'deletes a Compose application with sudo' => ['job' => DeleteResourceJob::class, 'args' => $delete('Application', 2, $everything), 'ssh' => [$containers], 'outcome' => 'done', 'check' => $gone('service_databases', 4)],
        'deletes an application on two servers' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('Application', 3),
            'before' => $alone(3),
            'ssh' => [$containers, ['match' => 'name=deployment-3-in_progress', 'stdout' => "deployment-3-in_progress-0\n"]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($ssh($result))->toContain('192.0.2.10', '192.0.2.11'),
        ],
        'skips the additional server where the stop failed' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('Application', 3),
            'before' => $alone(3),
            'ssh' => [['match' => 'docker ps', 'host' => '192.0.2.11', ...$refused], $containers],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('could not be stopped on server'),
        ],
        'deletes an application on a server that is not usable' => ['job' => DeleteResourceJob::class, 'args' => $delete('Application', 4, $everything), 'outcome' => 'done', 'check' => $gone('applications', 4)],
        'deletes an application on a swarm' => ['job' => DeleteResourceJob::class, 'args' => $delete('Application', 5), 'outcome' => 'done', 'check' => $gone('applications', 5)],
        'keeps the volumes, networks and files of an application' => ['job' => DeleteResourceJob::class, 'args' => $delete('Application', 1, $nothing), 'before' => $alone(1), 'ssh' => [$containers], 'outcome' => 'done', 'check' => fn (array $result) => expect($ssh($result))->not->toContain('volume rm')->not->toContain('rm -rf')],
        'deletes an application only from Coolify' => ['job' => DeleteResourceJob::class, 'args' => $delete('Application', 1, $fromCoolifyOnly), 'outcome' => 'done', 'check' => $gone('applications', 1)],
        'deletes an application in the trash when a command in the middle fails' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('Application', 1),
            'before' => $alone(1, fn () => DB::table('applications')->where('id', 1)->update(['deleted_at' => now()])),
            'ssh' => [$containers, ['match' => 'docker stop', ...$refused]],
            'outcome' => 'done',
            'check' => $gone('applications', 1),
        ],
        'never deletes a parent folder for an application with an unsafe uuid' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('Application', 1),
            'before' => $alone(1, fn () => DB::table('applications')->where('id', 1)->update(['uuid' => '..'])),
            'normalize' => $untold,
            'outcome' => 'done',
            'check' => fn (array $result) => expect($ssh($result))->not->toContain('rm -rf'),
        ],
        'tells the team about a configuration folder that stays' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('Application', 1),
            'before' => $alone(1, fn () => DB::table('applications')->where('id', 1)->update(['uuid' => '..'])),
            'outcome' => 'done',
            'runtimes' => ['go'],
            'check' => fn (array $result) => expect($ssh($result))->toContain("volume rm -f 'application-1-data'")->not->toContain('rm -rf')
                ->and(json_encode($result['queued']))->toContain('The configuration folder was not deleted, because the UUID of the resource is not valid.'),
        ],
        'starts the deployment that waits on the Coolify host' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('Application', 1),
            'ssh' => [$containers],
            'outcome' => 'done',
            'runtimes' => ['go'],
            'check' => fn (array $result) => expect($result['rows']['application_deployment_queues']['changed'][9]['status'])->toBe(['queued', 'in_progress'])
                ->and(json_encode($result['queued']))->toContain('"class":"App\\\\Jobs\\\\ApplicationDeploymentJob"', '"application_deployment_queue_id":9'),
        ],

        'deletes a preview with its volumes, files and builds' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('ApplicationPreview', 107),
            'ssh' => [$containers, ['match' => 'deployment-1-queued-7', 'stdout' => "deployment-1-queued-7\n"]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows']['application_previews']['removed'])->toBe([107])
                ->and($ssh($result))->toContain("'application-1-data-pr-7'", 'application-1-pr-7')->not->toContain('application-1-pr-12'),
        ],
        'deletes a preview of a Compose application with sudo' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('ApplicationPreview', 207),
            'ssh' => [$containers, ['match' => 'network inspect', 'stdout' => '{"a":{"Name":"coolify-proxy"}}']],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($ssh($result))->toContain('application-2_data-pr-7', 'network rm')->not->toContain('volume rm application-2_kept'),
        ],
        'keeps the network of a preview that another container uses' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('ApplicationPreview', 207),
            'ssh' => [['match' => 'network inspect', 'stdout' => '{"a":{"Name":"coolify-proxy"},"b":{"Name":"web"}}']],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($ssh($result))->not->toContain('network rm'),
        ],
        'fails when a preview volume is in use, and keeps the preview in the trash' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('ApplicationPreview', 112),
            'ssh' => [['match' => 'docker volume rm', ...$inUse]],
            'outcome' => 'failed',
            'check' => fn (array $result) => expect($result['rows']['application_previews']['changed'][112])->toHaveKey('deleted_at'),
        ],
        'deletes a preview in the trash whose volume is gone' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('ApplicationPreview', 112),
            'before' => fn () => DB::table('application_previews')->where('id', 112)->update(['deleted_at' => now()]),
            'ssh' => [['match' => 'docker volume rm', 'stderr' => 'Error response from daemon: get data: volume data not found', 'exit_code' => 1]],
            'outcome' => 'done',
            'check' => $gone('application_previews', 112),
        ],
        'deletes a preview on a swarm' => ['job' => DeleteResourceJob::class, 'args' => $delete('ApplicationPreview', 507), 'outcome' => 'done', 'check' => fn (array $result) => expect($ssh($result))->toContain('docker stack rm')],
        'deletes a preview on a server that does not respond' => ['job' => DeleteResourceJob::class, 'args' => $delete('ApplicationPreview', 107), 'ssh' => [$unreachable], 'outcome' => 'failed'],
        'keeps production when a preview has no pull request' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('ApplicationPreview', 107),
            'before' => fn () => DB::table('application_previews')->where('id', 107)->update(['pull_request_id' => 0]),
            'runtimes' => ['go'],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])->and($result['rows']['application_previews']['removed'])->toBe([107]),
        ],
        'deletes a preview without an application' => [
            'job' => DeleteResourceJob::class,
            'args' => $delete('ApplicationPreview', 107),
            'before' => fn () => DB::table('applications')->where('id', 1)->update(['deleted_at' => now()]),
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])->and($result['rows']['application_previews']['removed'])->toBe([107]),
        ],

        'deletes a server with its resources' => [
            'job' => DeleteServer::class,
            'args' => ['serverId' => 1],
            'before' => $trashed(1),
            'ssh' => [$containers],
            'outcome' => 'done',
            'check' => function (array $result) use ($ssh) {
                expect($result['rows'])->toHaveKeys(['servers', 'applications', 'services', 'standalone_postgresqls', 'server_settings', 'standalone_dockers', 'github_runner_configs', 'notification_throttles'])
                    ->and($result['rows']['servers']['removed'])->toBe([1])
                    ->and($result['rows']['github_runner_executions']['removed'])->toHaveCount(5)
                    ->and($ssh($result))->toContain('docker rm -f coolify-sentinel', 'application-2-data', 'service-2-web-data')
                    ->and(json_encode($result['queued']))->toContain('DeregisterGithubRunnerJob');
            },
        ],
        'keeps the containers of a deleted server' => ['job' => DeleteServer::class, 'args' => ['serverId' => 1, 'removeResourcesFromServer' => false], 'before' => $trashed(1), 'outcome' => 'done', 'check' => fn (array $result) => expect($ssh($result))->toContain('coolify-sentinel')->not->toContain('volume rm')],
        'finishes the deletion of a server without settings' => ['job' => DeleteServer::class, 'args' => ['serverId' => 1], 'before' => function () use ($trashed) {
            $trashed(1)();
            DB::table('server_settings')->where('server_id', 1)->delete();
        }, 'outcome' => 'done', 'runtimes' => ['go'], 'check' => $gone('servers', 1)],
        'deletes a server that is not usable' => ['job' => DeleteServer::class, 'args' => ['serverId' => 2], 'before' => $trashed(2), 'outcome' => 'done', 'check' => $gone('servers', 2)],
        'deletes a swarm server' => ['job' => DeleteServer::class, 'args' => ['serverId' => 3], 'before' => $trashed(3), 'outcome' => 'done', 'check' => $gone('servers', 3)],
        'deletes a server that does not respond' => ['job' => DeleteServer::class, 'args' => ['serverId' => 1], 'before' => $trashed(1), 'ssh' => [$unreachable], 'outcome' => 'done', 'check' => $gone('servers', 1)],
        'deletes only the archive of a transferred server' => [
            'job' => DeleteServer::class,
            'args' => ['serverId' => 1, 'deleteFromHetzner' => true, 'hetznerServerId' => 5],
            'before' => function () use ($trashed) {
                $trashed(1)();
                DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])]);
            },
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['outside'])->toEqual(['ssh' => [], 'http' => []])->and(json_encode($result['queued']))->not->toContain('DeregisterGithubRunnerJob')->and($result['rows']['servers']['removed'])->toBe([1]),
        ],
        'keeps a server whose resource cannot be deleted' => [
            'job' => DeleteServer::class,
            'args' => ['serverId' => 1],
            'before' => function () use ($trashed) {
                $trashed(1)();
                DB::statement("CREATE FUNCTION refuse() RETURNS trigger AS 'BEGIN RAISE EXCEPTION ''kept''; END' LANGUAGE plpgsql");
                DB::statement('CREATE TRIGGER refuse BEFORE DELETE ON services FOR EACH ROW EXECUTE FUNCTION refuse()');
            },
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows'])->not->toHaveKeys(['servers', 'services'])->and($result['rows']['applications']['removed'])->toBe([2]),
        ],
        'deletes a Hetzner server with the token of the server' => [
            'job' => DeleteServer::class,
            'args' => ['serverId' => 1, 'deleteFromHetzner' => true],
            'before' => function () use ($trashed) {
                $trashed(1)();
                DB::table('servers')->where('id', 1)->update(['hetzner_server_id' => 55, 'cloud_provider_token_id' => DB::table('cloud_provider_tokens')->where('uuid', 'second-hetzner')->value('id')]);
            },
            'http' => [['match' => '/servers/55', 'body' => ['action' => ['id' => 1]]]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])->and(json_encode($result['outside']['http']))->toContain('second-hetzner'),
        ],
        'deletes a server from Coolify when Hetzner refuses' => [
            'job' => DeleteServer::class,
            'args' => ['serverId' => 404, 'deleteFromHetzner' => true, 'hetznerServerId' => 56, 'cloudProviderTokenId' => 999, 'teamId' => 0],
            'http' => [['match' => '/servers/56', 'status' => 403, 'body' => ['error' => ['code' => 'protected', 'message' => 'server is protected']]]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('HetznerDeletionFailed', 'server is protected'),
        ],
        'fails for a server that is gone without a token' => ['job' => DeleteServer::class, 'args' => ['serverId' => 404, 'deleteFromHetzner' => true, 'hetznerServerId' => 56, 'teamId' => 0], 'outcome' => 'failed', 'check' => fn (array $result) => expect($result['outside']['http'])->toBe([])],
        'reports a missing Hetzner token' => [
            'job' => DeleteServer::class,
            'args' => ['serverId' => 404, 'deleteFromHetzner' => true, 'hetznerServerId' => 56, 'cloudProviderTokenId' => 999, 'teamId' => 1],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('No Hetzner token found'),
        ],
        'deletes a Vultr instance' => ['job' => DeleteServer::class, 'args' => ['serverId' => 1, 'deleteFromVultr' => true, 'vultrInstanceId' => 'abc-1'], 'before' => $trashed(1), 'http' => [['match' => '/instances/abc-1', 'status' => 204]], 'outcome' => 'done', 'check' => $gone('servers', 1)],
        'keeps a server in the trash when Vultr refuses' => ['job' => DeleteServer::class, 'args' => ['serverId' => 1, 'deleteFromVultr' => true, 'vultrInstanceId' => 'abc-1'], 'before' => $trashed(1), 'http' => [['match' => '/instances/abc-1', 'status' => 403, 'body' => ['error' => 'no']]], 'outcome' => 'failed', 'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('servers')],
        'deletes a droplet' => ['job' => DeleteServer::class, 'args' => ['serverId' => 1, 'deleteFromDigitalOcean' => true, 'digitalOceanDropletId' => 77], 'before' => $trashed(1), 'http' => [['match' => '/droplets/77', 'status' => 204]], 'outcome' => 'done', 'check' => $gone('servers', 1)],
        'disables the renewal of a Hostinger VPS' => [
            'job' => DeleteServer::class,
            'args' => ['serverId' => 1, 'deleteFromHostinger' => true, 'hostingerVirtualMachineId' => 88],
            'before' => $trashed(1),
            'http' => [['match' => '/virtual-machines/88', 'body' => ['id' => 88, 'subscription_id' => 'sub_1']], ['match' => '/auto-renewal/disable', 'body' => ['message' => 'ok']]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['http'], JSON_UNESCAPED_SLASHES))->toContain('/subscriptions/sub_1/auto-renewal/disable')->and($ssh($result))->toContain('coolify-sentinel'),
        ],
        'fails for a Hostinger VPS without a subscription' => ['job' => DeleteServer::class, 'args' => ['serverId' => 1, 'deleteFromHostinger' => true, 'hostingerVirtualMachineId' => 88], 'before' => $trashed(1), 'http' => [['match' => '/virtual-machines/88', 'body' => ['id' => 88]]], 'outcome' => 'failed'],
    ]),
];
