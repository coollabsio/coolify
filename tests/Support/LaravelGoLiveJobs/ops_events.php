<?php

use App\Events\CloudflareTunnelChanged;
use App\Events\DatabaseImportFinished;
use App\Events\ServerPackagesUpdateFinished;
use App\Events\ServiceStartFinished;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\Team;
use App\Support\DatabaseImport\DatabaseImportCleanup;
use App\Support\ResourceStartActivity;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Storage;
use Spatie\Activitylog\Models\Activity;

// The events at the end of a remote process, with their listener. Server 1 has a non-root user.
$run = fn (string $class, array $data, array $more = []): array => $more + ['job' => $class, 'args' => ['data' => $data], 'outcome' => 'done', 'env' => ['COOLIFY_GO_JOBS' => 'Events']];
// The files of the disposable installation, and not of this checkout.
$files = function () {
    config(['filesystems.disks.local.root' => storage_path('app')]);

    return Storage::forgetDisk('local')->disk('local');
};
$operation = '0b7f7e1c-4f6e-4a53-9d52-1f3c5a1d2e3f';
$import = ['serverId' => 0, 'operationUuid' => $operation, 'container' => "db'1", 'containerTmpPath' => "/tmp/restore_$operation", 'scriptPath' => "/tmp/restore_$operation.sh"];
$claimed = ['cache' => ["database-import-cleanup:$operation"]];
$ssh = fn (array $result): string => json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES);

$container = fn (string $service, string $status, ?string $health = null, array $labels = []): string => json_encode([
    'Name' => "/$service-service-1", 'State' => ['Status' => $status] + ($health ? ['Health' => ['Status' => $health]] : []),
    'Config' => ['Labels' => $labels + ['coolify.serviceUuid' => 'service-1', 'com.docker.compose.service' => $service, 'com.docker.compose.container-number' => '1']],
]);
$inspect = fn (string ...$containers): array => ['match' => 'docker container inspect', 'stdout' => implode("\n", $containers)];
$started = fn (array $ssh, array $more = []): array => $run(ServiceStartFinished::class, ['service_id' => 1, 'team_id' => 0], $more + ['ssh' => $ssh]);

$healthy = ['match' => 'docker inspect coolify-cloudflared', 'stdout' => 'true'];
$tunnel = fn (int $server, array $more = [], ?string $domain = 'ssh.example.com'): array => $run(CloudflareTunnelChanged::class, ['server_id' => $server, 'team_id' => 0, 'ssh_domain' => $domain], $more);

$packages = fn (array $more, ?int $activity, array $case = []): array => $run(ServerPackagesUpdateFinished::class, [
    'update_id' => $activity === null ? 'unknown' : "update-$activity", 'server_uuid' => 'server-1', 'packages' => ['curl', 'openssl'], 'package_manager' => 'apt',
    'actor_id' => 0, 'actor_name' => 'Ada', 'actor_email' => 'ada@example.com', ...$more], $case + ['cache' => ['server-patch-check-running:server-1']]);

return [
    'idle' => ['ignores an event without the server', 'ignores a service of another team', 'ignores a tunnel of another team',
        'ignores the packages of an unknown server'],
    'seed' => function () use ($operation) {
        InstanceSettings::forceCreate(['id' => 0]);
        Team::factory()->create(['id' => 0]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach ([0 => 'root', 1 => 'deploy'] as $id => $name) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 0, 'user' => $name, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        $environment = Environment::where('project_id', Project::factory()->create(['team_id' => 0])->id)->firstOrFail();
        $destination = Server::find(1)->standaloneDockers()->firstOrFail();
        Service::factory()->create(['id' => 1, 'uuid' => 'service-1', 'server_id' => 1, 'environment_id' => $environment->id, 'destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass(),
            'docker_compose_raw' => "services:\n  web:\n    image: nginx\n  init:\n    image: busybox\n    exclude_from_hc: true\n  db:\n    image: postgres\n"]);
        ServiceApplication::forceCreate(['id' => 1, 'service_id' => 1, 'uuid' => 'part-web', 'name' => 'web', 'status' => 'exited']);
        ServiceApplication::forceCreate(['id' => 2, 'service_id' => 1, 'uuid' => 'part-init', 'name' => 'init', 'status' => 'exited']);
        ServiceDatabase::forceCreate(['id' => 1, 'service_id' => 1, 'uuid' => 'part-db', 'name' => 'db', 'status' => 'running:healthy']);
        S3Storage::forceCreate(['id' => 1, 'uuid' => 's3-1', 'name' => 'Uploads', 'region' => 'eu-central-1', 'key' => 's3-key', 'secret' => 's3-secret', 'bucket' => 'bucket', 'endpoint' => 'http://s3.example.com', 'team_id' => 0, 'is_usable' => true]);
        $activity = function (int $id, array $properties): void {
            $activity = (new Activity)->forceFill(['id' => $id, 'log_name' => 'default', 'description' => '[]', 'event' => 'inline']);
            $activity->properties = collect($properties);
            $activity->save();
        };
        $stopped = ['operation' => ResourceStartActivity::DATABASE_IMPORT_OPERATION, 'operation_uuid' => $operation, 'status' => 'in_progress'];
        $activity(1, $stopped + [DatabaseImportCleanup::STOP_REASON_PROPERTY => 'The import timed out.']);
        $activity(2, $stopped);
        $activity(3, ['type_uuid' => 'update-3', 'status' => 'finished', 'exitCode' => 0]);
        $activity(4, ['type_uuid' => 'update-4', 'status' => 'error', 'exitCode' => 100]);
    },

    'cases' => [
        'cleans up after an import' => $run(DatabaseImportFinished::class, $import + ['containerName' => 'restore-1', 'serverTmpPath' => '/tmp/coolify/backup.sql', 'credentialTmpPath' => '/tmp/secret.env'], $claimed + [
            'check' => fn (array $result) => expect($ssh($result))->toContain('docker rm -f', '/tmp/secret.env')->not->toContain('kill'),
        ]),
        'cleans up on a non-root server' => $run(DatabaseImportFinished::class, ['serverId' => 1, 'containerName' => 'restore-1'] + $import, $claimed),
        'leaves files outside of the temporary directory' => $run(DatabaseImportFinished::class, ['scriptPath' => '/etc/passwd', 'serverTmpPath' => '/tmp/../etc/passwd', 'credentialTmpPath' => '/tmp/%2e%2e/etc/shadow'] + $import, $claimed + [
            'check' => fn (array $result) => expect($ssh($result))->toContain('docker exec')->not->toContain('/etc/'),
        ]),
        'stops the restore and fails the import that waits for it' => $run(DatabaseImportFinished::class, $import + ['stopRestore' => true], $claimed + [
            'check' => fn (array $result) => expect(array_keys($result['rows']['activity_log']['changed']))->toBe([1])
                ->and($result['rows']['activity_log']['changed'][1]['properties'][1]['error'])->toBe('The import timed out. The import was stopped. The database may be partly restored.')
                ->and($ssh($result))->toContain('kill -$sig'),
        ]),
        'stops the restore on a non-root server' => $run(DatabaseImportFinished::class, ['serverId' => 1, 'stopRestore' => true] + $import, $claimed),
        'cleans up without an operation' => $run(DatabaseImportFinished::class, ['operationUuid' => 'x'] + $import + ['stopRestore' => true]),
        'does not clean up twice' => $run(DatabaseImportFinished::class, $import, $claimed + ['before' => fn () => DatabaseImportCleanup::claim($operation)]),
        'cleans up again after an error' => $run(DatabaseImportFinished::class, $import, $claimed + ['outcome' => 'retried', 'ssh' => [['match' => 'docker exec', 'stderr' => 'broken', 'exit_code' => 1]]]),
        'ignores an event without the server' => $run(DatabaseImportFinished::class, ['serverId' => 99] + $import),
        'deletes the upload of the browser' => $run(DatabaseImportFinished::class, $import + ['uploadTeamId' => 0, 'uploadId' => $operation], $claimed + [
            'http' => [['match' => 'DELETE ', 'status' => 204]],
            'before' => fn () => $files()->put("upload/s3-imports/0/$operation.json", json_encode(['team_id' => 0, 'upload_id' => $operation, 'storage_id' => 1, 'key' => "coolify-uploads/database-imports/0/db/$operation/dump.sql",
                'multipart_upload_id' => null, 'resource_uuid' => 'db', 'name' => 'dump.sql', 'size' => 1])),
            'normalize' => function (array $result) use ($operation, $files): array {
                $result['marker'] = $files()->exists("upload/s3-imports/0/$operation.json");
                $result['outside']['http'] = array_map(fn (array $request): array => array_diff_key($request, ['headers' => 1]), $result['outside']['http']);

                return $result;
            },
            'check' => fn (array $result) => expect($result['marker'])->toBeFalse()->and($result['outside']['http'])->toHaveCount(1),
        ]),

        'stores the status of the started parts' => $started([$inspect($container('web', 'running', 'healthy'), $container('init', 'exited'), $container('db', 'running', 'healthy'))], [
            'check' => fn (array $result) => expect($result['rows']['service_applications']['changed'][1]['status'][1])->toBe('running:healthy')
                ->and(json_encode($result['queued']))->toContain('ServiceStatusChanged'),
        ]),
        'waits for the first health check' => $started([['match' => 'docker container inspect', 'sequence' => [['stdout' => $container('web', 'running', 'starting')], ['stdout' => $container('web', 'running', 'unhealthy')]]]]),
        'ignores one-off containers' => $started([$inspect($container('web', 'running', 'healthy', ['com.docker.compose.oneoff' => 'True']))]),
        'sends the status event without containers' => $started([]),
        'ignores a service of another team' => $run(ServiceStartFinished::class, ['service_id' => 1, 'team_id' => 5]),

        'uses a healthy tunnel' => $tunnel(0, ['ssh' => [$healthy], 'check' => fn (array $result) => expect($result['rows']['servers']['changed'][0]['ip'][1])->toBe('ssh.example.com')
            ->and($result['rows']['server_settings']['changed'])->not->toBeEmpty()->and(json_encode($result['queued']))->toContain('CloudflareTunnelConfigured')]),
        'uses a healthy tunnel of a non-root server' => $tunnel(1, ['ssh' => [$healthy]]),
        'keeps the address without a domain' => $tunnel(0, ['ssh' => [$healthy]], null),
        'does not use an unhealthy tunnel' => $tunnel(0, ['ssh' => [['match' => 'docker inspect coolify-cloudflared', 'stdout' => 'false', 'exit_code' => 1]]]),
        'ignores a tunnel of another team' => $run(CloudflareTunnelChanged::class, ['server_id' => 0, 'team_id' => 5, 'ssh_domain' => 'ssh.example.com']),

        'audits an update of packages' => $packages([], 3, ['check' => fn (array $result) => expect(json_encode($result['rows']['audit_events']))->toContain('packages_update_finished', 'success', 'openssl')
            ->and(json_encode($result['queued']))->toContain('ServerPatchCheckJob')->not->toContain('ScanHostPackagesJob')]),
        'audits a failed update of all packages' => $packages(['packages' => []], 4),
        'audits the removal of unused packages and scans the server' => $packages(['packages' => [], 'action' => 'remove_unused'], 3, [
            'before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['is_image_scan_enabled' => true]),
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('ScanHostPackagesJob'),
        ]),
        'audits an update without its activity' => $packages([], null),
        'ignores the packages of an unknown server' => $packages(['server_uuid' => 'gone'], 3),
    ],
];
