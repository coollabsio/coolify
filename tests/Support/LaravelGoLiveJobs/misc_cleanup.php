<?php

use App\Actions\Server\CleanupDocker;
use App\Jobs\CleanupHelperContainersJob;
use App\Jobs\CleanupOrphanedPreviewContainersJob;
use App\Jobs\DockerCleanupJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Notifications\Server\DockerCleanupFailed;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

$server = fn (int $id, array $more = []): array => ['server' => ['model' => 'Server', 'id' => $id], ...$more];
$ssh = fn (array $result): string => json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES);
$disk = fn (string ...$percent): array => ['match' => 'df / --output', 'sequence' => array_map(fn (string $value): array => ['stdout' => $value], $percent)];
$image = fn (string $repository, string $tag, string $day, string $id = '', string $digest = '<none>'): string => "$repository#$tag#2026-02-$day 10:00:00 +0000 UTC#$digest#$id";
$images = ['match' => "docker images --format '{{.Repository}}#", 'stdout' => implode("\n", [
    $image('application-1', 'new', '20', 'aaa1'), $image('application-1', 'older', '10', 'aaa2'), $image('application-1', 'oldest', '01', 'aaa3'), $image('application-1', 'running', '02', 'aaa4'),
    $image('application-1', 'pr-7', '21', 'aaa5'), $image('application-1', 'new-build', '20', 'aaa6'), $image('application-1', 'oldest-build', '01', 'aaa7'), $image('application-1', 'running-build', '02', 'aaa8'),
    $image('application-1_web', '1.0', '05', 'bbb1'), $image('application-1_web', '2.0', '06', 'bbb2'), $image('application-1_web', '3.0', '07', 'bbb3'), $image('application-1_web', '1-build', '07', 'bbb4'),
    $image('ghcr.io/acme/shop', '<none>', '03', 'ccc1', 'sha256:1111'), $image('ghcr.io/acme/shop', '<none>', '04', 'ccc2', 'sha256:2222'), $image('ghcr.io/acme/shop', 'v1', '05', 'ccc3'), $image('ghcr.io/acme/shop', 'v2', '06', 'ccc4'),
    $image('ghcr.io/acme/shop/other', 'v0', '01', 'ddd1'), $image('<none>', '<none>', '01', 'eee1'), $image('nginx', 'latest', '01', 'fff1'),
])."\n"];
$inUse = ['match' => "docker ps -a --format '{{.Names}}#{{.Image}}'", 'stdout' => "application-1-1#application-1:running\nshop-1#ccc1\n"];
$removed = ['match' => 'docker rmi \'', 'stdout' => "Untagged: application-1:oldest from 192.0.2.10\n"];
$prune = ['match' => 'docker builder prune', 'stdout' => 'Total: 5GB'];
$holdLock = function (int $id): void {
    Cache::lock("laravel-queue-overlap:docker-cleanup-server-$id", 660)->get();
};
$occurrence = ['occurrenceUuid' => 'occurrence-1'];
$container = fn (string $id, string $name, array $labels): string => json_encode(['ID' => $id, 'Names' => $name, 'Labels' => implode(',', array_map(fn ($key, $value) => "$key=$value", array_keys($labels), $labels))]);
$helper = fn (string $id, string $name): array => ['ID' => $id, 'Names' => $name, 'Image' => 'ghcr.io/coollabsio/coolify-helper:1.0'];
$rclone = fn (string $id, string $name, string $created): string => json_encode(['ID' => $id, 'Names' => $name, 'CreatedAt' => $created]);
$helpers = ['match' => 'jq -s \'map(', 'stdout' => json_encode([
    $helper('h1', 'deployment-finished'), $helper('h2', 'deployment-active'), $helper('h3', 'deployment-unknown'), $helper('h4', 'backup-of-database-running'), $helper('h5', 'backup-of-gone'),
    $helper("h6'; reboot", 'backup-of-database-done'), $helper('h7', 'backup-of-import-running'), $helper('', 'backup-of-gone'), ['ID' => 'h9', 'Names' => ''],
])];
// Go filters the list itself. Its list also has a warning of the server and a container of another image.
$helperLines = ['match' => "docker container ps --format '{{json .}}'", 'optional' => true, 'stdout' => implode("\n", ['WARNING: bad plugin', json_encode(['ID' => 'x1', 'Names' => 'backup-of-gone', 'Image' => 'postgres:16']), ...array_map(json_encode(...), json_decode($helpers['stdout'], true))])];
$withoutJq = function (array $result): array {
    foreach ($result['outside']['ssh'] as &$call) {
        if (is_string($call['stdin'] ?? null)) {
            $call['stdin'] = preg_replace('/ \| (sudo )?jq -s \'map\(select\(\.Image\|test\("[^"]*"\)\)\)\'/', '', $call['stdin']);
        }
    }

    return $result;
};
$rclones = ['match' => 'label=coolify.type=rclone', 'stdout' => implode("\n", [
    $rclone('r1', 'volume-backup-volume-running', '2026-03-04 04:00:00 +0000 UTC'), $rclone('r2', 'volume-backup-gone', '2026-03-04 04:00:00 +0000 UTC'), $rclone('r3', 's3-restore-gone', '2026-03-04 05:00:00 +0000 UTC'),
    $rclone('r4', 'something', '2026-03-04 06:00:00 +0200 CEST'), 'not json', $rclone('r5', 's3-restore-import-running', '2026-03-01 04:00:00 +0000 UTC'),
])];

return [
    // These jobs must change nothing.
    'idle' => [
        'drops an occurrence that another run has',
        'drops a cleanup after a stop while another one runs',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
        Team::factory()->create(['id' => 0])->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/team', 'docker_cleanup_success_webhook_notifications' => true]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => 0])->id]);
        foreach ([0 => 'root', 1 => 'deploy', 2 => 'root'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server-$id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'force_docker_cleanup' => false, 'docker_cleanup_threshold' => 80]);
        DB::table('server_settings')->where('server_id', 2)->update(['is_usable' => false]);
        $docker = fn (int $server): int => StandaloneDocker::where('server_id', $server)->value('id');
        foreach ([1 => [0, null], 2 => [1, 'ghcr.io/acme/shop'], 3 => [2, null]] as $id => [$server, $image]) {
            Application::factory()->create(['id' => $id, 'uuid' => "application-$id", 'environment_id' => $environment->id, 'destination_id' => $docker($server), 'docker_registry_image_name' => $image]);
        }
        // Application 2 also runs on server 0.
        DB::table('additional_destinations')->insert(['application_id' => 2, 'server_id' => 0, 'standalone_docker_id' => $docker(0), 'status' => 'running:healthy']);
        ApplicationPreview::forceCreate(['id' => 7, 'uuid' => 'preview-7', 'application_id' => 1, 'pull_request_id' => 7, 'pull_request_html_url' => 'https://example.com', 'status' => 'running']);
        ApplicationPreview::forceCreate(['id' => 8, 'uuid' => 'preview-8', 'application_id' => 1, 'pull_request_id' => 8, 'pull_request_html_url' => 'https://example.com', 'status' => 'running', 'deleted_at' => now()]);
        foreach (['finished' => 'finished', 'active' => 'in_progress'] as $name => $status) {
            ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate(['application_id' => '3', 'deployment_uuid' => "deployment-$name", 'status' => $status, 'server_id' => 2, 'logs' => '[]']));
        }
        DB::table('scheduled_job_deliveries')->insert(['uuid' => 'occurrence-1', 'schedule_key' => 'docker-cleanup:1', 'job_type' => 'docker_cleanup', 'resource_id' => 1, 'payload' => '{}', 'status' => 'enqueued', 'scheduled_for' => now(), 'created_at' => now(), 'updated_at' => now()]);

        $service = Service::factory()->create(['id' => 1, 'uuid' => 'service-1', 'server_id' => 0, 'environment_id' => $environment->id, 'destination_id' => $docker(0), 'destination_type' => StandaloneDocker::class]);
        $database = ServiceDatabase::forceCreate(['service_id' => $service->id, 'uuid' => 'service-database', 'name' => 'db', 'status' => 'running']);
        $row = ['created_at' => now(), 'updated_at' => now()];
        $schedule = DB::table('scheduled_database_backups')->insertGetId(['uuid' => 'schedule', 'team_id' => 0, 'frequency' => 'daily', 'database_type' => ServiceDatabase::class, 'database_id' => $database->id, ...$row]);
        DB::table('scheduled_database_backup_executions')->insert(['uuid' => 'database-running', 'scheduled_database_backup_id' => $schedule, 'status' => 'running', ...$row]);
        DB::table('scheduled_database_backup_executions')->insert(['uuid' => 'database-done', 'scheduled_database_backup_id' => $schedule, 'status' => 'success', ...$row]);
        $volume = DB::table('scheduled_volume_backups')->insertGetId(['uuid' => 'volume-schedule', 'team_id' => 0, 'frequency' => 'daily', 'backupable_type' => 'x', 'backupable_id' => 1, ...$row]);
        DB::table('scheduled_volume_backup_executions')->insert(['uuid' => 'volume-running', 'scheduled_volume_backup_id' => $volume, 'status' => 'running', ...$row]);
        activity()->withProperties(['operation' => 'database_import', 'status' => 'in_progress', 'operation_uuid' => 'import-running'])->event('inline')->log('[]');
    },

    'cases' => [
        'cleans up Docker by hand' => [
            'job' => DockerCleanupJob::class,
            'args' => $server(0, ['manualCleanup' => true, 'deleteUnusedVolumes' => true, 'deleteUnusedNetworks' => true]),
            'ssh' => [$disk('91', '55'), $images, $inUse, $removed, $prune],
            'cache' => ['docker-cleanup-last-run-server-0'],
            'outcome' => 'done',
            'check' => function (array $result) use ($ssh) {
                $execution = current($result['rows']['docker_cleanup_executions']['added']);
                expect($execution['status'])->toBe('success')->and($execution['message'])->toContain('Disk usage before: 91%, Disk usage after: 55%')
                    ->and($ssh($result))->toContain("'application-1:oldest'", "'application-1:pr-7'", "'application-1:oldest-build'", "'application-1_web:1.0'", 'ghcr.io/acme/shop@sha256:2222', 'docker volume prune', 'docker network prune')
                    ->not->toContain("'application-1:running'")->not->toContain("'application-1:older'")->not->toContain('sha256:1111')->not->toContain('shop/other')->not->toContain("'nginx");
            },
        ],
        'cleans up Docker with sudo above the threshold and completes the occurrence' => [
            'job' => DockerCleanupJob::class,
            'args' => $server(1, $occurrence),
            'before' => fn () => DB::table('notification_throttles')->insert(['notifiable_type' => Server::class, 'notifiable_id' => 1, 'notification' => DockerCleanupFailed::class, 'sent_at' => now()]),
            'ssh' => [$disk('80', '80'), $images, $inUse],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('no disk space was saved', 'ScheduledJobRecovered', 'https:\/\/coolify.example.com\/server\/server-1')
                ->and($result['rows'])->toHaveKeys(['scheduled_job_deliveries', 'notification_throttles']),
        ],
        'does nothing below the threshold' => ['job' => DockerCleanupJob::class, 'args' => $server(0), 'ssh' => [$disk('79')], 'outcome' => 'done', 'check' => fn (array $result) => expect($ssh($result))->toContain('df /')->not->toContain('docker')],
        'cleans up when the disk usage is not known' => ['job' => DockerCleanupJob::class, 'args' => $server(0), 'ssh' => [$disk('')], 'outcome' => 'done', 'check' => fn (array $result) => expect(json_encode($result['rows']))->toContain('no disk usage could be determined')],
        'saves disk space with a forced cleanup' => [
            'job' => DockerCleanupJob::class,
            'args' => $server(0),
            'before' => fn () => DB::table('server_settings')->where('server_id', 0)->update(['force_docker_cleanup' => true, 'disable_application_image_retention' => true]),
            'ssh' => [$disk('10', '9'), $images, $inUse],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['rows']))->toContain('Forced Docker cleanup')->and($ssh($result))->toContain("'application-1:new'"),
        ],
        'keeps the build cache and the images of a running deployment' => [
            'job' => DockerCleanupJob::class,
            'args' => $server(0),
            'before' => fn () => DB::table('application_deployment_queues')->insert(['application_id' => '1', 'deployment_uuid' => 'building', 'status' => 'in_progress', 'server_id' => 1, 'build_server_id' => 0, 'created_at' => now(), 'updated_at' => now()->subMinutes(59)]),
            'ssh' => [$disk('95', '94'), $images, $inUse],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['rows']))->toContain('Saved 1% disk space', 'because deployment building')->and($ssh($result))->not->toContain('docker builder prune')->not->toContain("'application-1:pr-7'"),
        ],
        'ignores a stuck deployment' => [
            'job' => DockerCleanupJob::class,
            'args' => $server(0),
            'before' => fn () => DB::table('application_deployment_queues')->insert(['application_id' => '1', 'deployment_uuid' => 'stuck', 'status' => 'in_progress', 'server_id' => 0, 'created_at' => now(), 'updated_at' => now()->subHours(3)]),
            'ssh' => [$disk('95', '94'), $images, $inUse],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($ssh($result))->toContain('docker builder prune', "'application-1:pr-7'"),
        ],
        'cleans up although every command fails' => ['job' => DockerCleanupJob::class, 'args' => $server(0, ['manualCleanup' => true]), 'ssh' => [['match' => '', 'stderr' => 'Cannot connect to the Docker daemon', 'exit_code' => 1]], 'outcome' => 'done'],
        'reports a server that is not usable' => ['job' => DockerCleanupJob::class, 'args' => $server(2, $occurrence), 'outcome' => 'done', 'check' => fn (array $result) => expect(json_encode($result['rows']))->toContain('Server is not functional')],
        'reports a disk usage that is lost during the cleanup' => ['job' => DockerCleanupJob::class, 'args' => $server(0), 'ssh' => [$disk('95', '')], 'outcome' => 'failed', 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('DockerCleanupFailed')],
        'drops an occurrence that another run has' => [
            'job' => DockerCleanupJob::class,
            'args' => $server(1, $occurrence),
            'before' => fn () => DB::table('scheduled_job_deliveries')->update(['status' => 'claimed', 'claim_token' => 'other']),
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows'])->toBe([]),
        ],
        'skips an occurrence while another cleanup runs' => ['job' => DockerCleanupJob::class, 'args' => $server(1, $occurrence), 'before' => fn () => $holdLock(1), 'outcome' => 'done', 'check' => fn (array $result) => expect($result['rows']['scheduled_job_deliveries']['changed'])->not->toBeEmpty()],
        'waits with a manual cleanup while another cleanup runs' => ['job' => DockerCleanupJob::class, 'args' => $server(1, ['manualCleanup' => true]), 'before' => fn () => $holdLock(1), 'outcome' => 'retried', 'check' => fn (array $result) => expect($result['retry after'])->toBe(60)],
        'uses the registry and the helper version of the instance' => [
            'job' => DockerCleanupJob::class,
            'args' => $server(0, ['manualCleanup' => true]),
            'before' => fn () => DB::table('instance_settings')->update(['docker_registry_url' => 'ghcr.io', 'helper_version' => '99.1.0']),
            'ssh' => [$disk('91', '55')],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($ssh($result))->toContain('ghcr.io/coollabsio/coolify-helper:99.1.0'),
        ],
        'keeps the images of an application with special characters in its name' => ['job' => DockerCleanupJob::class, 'args' => $server(0, ['manualCleanup' => true]), 'before' => fn () => DB::table('applications')->where('id', 1)->update(['docker_registry_image_name' => "acme/it's+(shop)"]), 'ssh' => [$disk('91', '55')], 'outcome' => 'done'],

        'cleans up after a stop' => ['job' => CleanupDocker::class, 'delay' => 60, 'args' => $server(1, ['deleteUnusedVolumes' => false, 'deleteUnusedNetworks' => false, 'onlyAboveThreshold' => true]), 'ssh' => [$disk('80'), $images, $inUse], 'cache' => ['docker-cleanup-last-run-server-1'], 'outcome' => 'done', 'check' => fn (array $result) => expect($ssh($result))->toContain('docker builder prune')],
        'does nothing after a stop below the threshold' => ['job' => CleanupDocker::class, 'delay' => 60, 'args' => $server(1, ['deleteUnusedVolumes' => false, 'deleteUnusedNetworks' => false, 'onlyAboveThreshold' => true]), 'ssh' => [$disk('12')], 'outcome' => 'done', 'check' => fn (array $result) => expect($ssh($result))->toContain('df /')->not->toContain('docker')],
        'drops a cleanup after a stop while another one runs' => ['job' => CleanupDocker::class, 'delay' => 60, 'args' => $server(1), 'before' => fn () => $holdLock(1), 'outcome' => 'done', 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])],

        'removes the helper containers that nothing uses' => [
            'job' => CleanupHelperContainersJob::class,
            'args' => $server(0),
            'ssh' => [$helpers, $rclones, $helperLines],
            'normalize' => $withoutJq,
            'outcome' => 'done',
            'check' => function (array $result) use ($ssh) {
                expect($ssh($result))->toContain("rm -f 'h1'", "rm -f 'h5'", 'h6', "rm -f 'r2'", "rm -f 'r4'");
                foreach (['h2', 'h3', 'h4', 'h7', 'h9', 'r1', 'r3', 'r5'] as $id) {
                    expect($ssh($result))->not->toContain("rm -f '$id'");
                }
            },
        ],
        'removes helper containers with sudo' => ['job' => CleanupHelperContainersJob::class, 'args' => $server(1), 'ssh' => [$helpers, $rclones, $helperLines], 'normalize' => $withoutJq, 'outcome' => 'done'],
        'keeps helper containers when the list is not known' => ['job' => CleanupHelperContainersJob::class, 'args' => $server(0), 'ssh' => [['match' => 'docker container ps', 'stderr' => 'down', 'exit_code' => 1]], 'normalize' => $withoutJq, 'outcome' => 'done', 'check' => fn (array $result) => expect($ssh($result))->not->toContain('rm -f')],
        'reports an rclone container without a time' => ['job' => CleanupHelperContainersJob::class, 'args' => $server(0), 'ssh' => [['match' => 'label=coolify.type=rclone', 'stdout' => $rclone('r1', 'volume-backup-gone', '')]], 'normalize' => $withoutJq, 'outcome' => 'done', 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('CleanupHelperContainersJob failed with error')],
        'drops the cleanup of a deleted server' => ['job' => CleanupHelperContainersJob::class, 'args' => $server(404), 'outcome' => 'failed', 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])],

        'removes the containers of previews that do not exist' => [
            'job' => CleanupOrphanedPreviewContainersJob::class,
            'ssh' => [
                ['match' => 'docker ps -a --filter', 'host' => '192.0.2.10', 'stdout' => implode("\n", [
                    $container('1', 'keep-known', ['coolify.applicationUuid' => 'application-1', 'coolify.pullRequestId' => 7]),
                    $container('2', 'keep-trashed', ['coolify.applicationUuid' => 'application-1', 'coolify.pullRequestId' => 8]),
                    $container('3', 'remove-9', ['coolify.applicationUuid' => 'application-1', 'coolify.pullRequestId' => 9]),
                    $container('4', 'keep-main', ['coolify.applicationUuid' => 'application-1', 'coolify.pullRequestId' => 0]),
                    $container('5', 'keep-other-server', ['coolify.applicationUuid' => 'application-3', 'coolify.pullRequestId' => 9]),
                    $container('6', 'remove-additional', ['coolify.applicationUuid' => 'application-2', 'coolify.pullRequestId' => 1]),
                    $container('7', 'remove-legacy', ['coolify.applicationId' => 1, 'com.docker.compose.project' => 'application-1', 'coolify.pullRequestId' => 4]),
                    $container('8', 'keep-foreign', ['coolify.applicationId' => 1, 'coolify.pullRequestId' => 4]),
                    '{"Names":"remove-double","Labels":"coolify.pullRequestId=7,coolify.applicationUuid=application-1,coolify.pullRequestId=99"}',
                ])],
                ['match' => 'docker ps -a --filter', 'host' => '192.0.2.11', 'stdout' => $container('9', "it's", ['coolify.applicationUuid' => 'application-2', 'coolify.pullRequestId' => 5])],
            ],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($ssh($result))->toContain('remove-9', 'remove-additional', 'remove-legacy', 'remove-double', '192.0.2.11')->not->toContain("rm -f 'keep")->not->toContain('192.0.2.12'),
        ],
        'keeps every container when the list is broken' => ['job' => CleanupOrphanedPreviewContainersJob::class, 'ssh' => [['match' => 'docker ps', 'stdout' => $container('3', 'web', ['coolify.applicationUuid' => 'application-1', 'coolify.pullRequestId' => 9])."\n{broken"]], 'outcome' => 'done', 'check' => fn (array $result) => expect($ssh($result))->not->toContain('rm -f')],
        // In PHP, a line that is no container hides every container.
        'removes a container beside a warning of the server' => ['job' => CleanupOrphanedPreviewContainersJob::class, 'ssh' => [['match' => 'docker ps', 'stdout' => $container('3', 'web', ['coolify.applicationUuid' => 'application-1', 'coolify.pullRequestId' => 9])."\nWARNING: bad plugin"]], 'outcome' => 'done', 'runtimes' => ['go'], 'check' => fn (array $result) => expect($ssh($result))->toContain("docker rm -f 'web'")],
        'goes on when a container cannot be removed' => ['job' => CleanupOrphanedPreviewContainersJob::class, 'ssh' => [['match' => 'docker rm', 'stderr' => 'busy', 'exit_code' => 1], ['match' => 'docker ps', 'stdout' => $container('3', 'web', ['coolify.applicationUuid' => 'application-2', 'coolify.pullRequestId' => 9])]], 'outcome' => 'done'],
    ],
];
