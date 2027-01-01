<?php

use App\Jobs\CheckMissingDatabaseBackupsJob;
use App\Jobs\CheckMissingVolumeBackupsJob;
use App\Jobs\ScheduledTaskJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledJobDelivery;
use App\Models\ScheduledTask;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Notifications\Database\BackupMissing;
use App\Notifications\ScheduledTask\TaskFailed;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoStubs\Vault;

$run = fn (int $id, ?string $occurrence = null): array => ['task' => ['model' => 'ScheduledTask', 'id' => $id], 'occurrenceUuid' => $occurrence];
$container = fn (string $id, string $name, string $labels = '', string $status = 'Up 2 hours', string $created = '2026-03-03 10:00:00 +0000 UTC', string $state = 'running'): string => json_encode(
    ['ID' => $id, 'Names' => $name, 'Labels' => $labels, 'State' => $state, 'Status' => $status, 'CreatedAt' => $created])."\n";
$ps = fn (string ...$containers): array => ['match' => 'docker ps', 'stdout' => implode('', $containers)];
$one = $ps($container('a1', 'app-1'));
$service = fn (string $name): string => "coolify.applicationId=2,com.docker.compose.service=$name,x=y";
$occurrence = fn (string $status, int $task): Closure => fn () => ScheduledJobDelivery::create(['uuid' => 'occurrence-1', 'schedule_key' => "scheduled-task:$task",
    'scheduled_for' => now()->startOfMinute(), 'job_type' => 'scheduled-task', 'resource_id' => $task, 'payload' => [], 'status' => $status]);
$task = fn (int $id, array $values): Closure => fn () => DB::table('scheduled_tasks')->where('id', $id)->update($values);
$throttled = fn (string $model, int $id, string $notification, string $at = '2026-03-04 01:00:00'): bool => DB::table('notification_throttles')->insert(
    ['notifiable_type' => "App\\Models\\$model", 'notifiable_id' => $id, 'notification' => $notification, 'sent_at' => $at]);
$execution = fn (array $result): array => array_values($result['rows']['scheduled_task_executions']['added'])[0];
$queued = fn (array $result): string => json_encode($result['queued']);
$remote = function (): void {
    Vault::link(Application::findOrFail(1));
    Vault::variables(Application::findOrFail(1), ['TOKEN' => '{{vault.TOKEN}}', 'LINES' => '{{vault.LINES}}', 'OPS' => '{{vault.ops.TOKEN}}']);
};

return [
    // These jobs must change nothing.
    'idle' => [
        'does not run an occurrence twice',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
        $team = Team::factory()->create(['id' => 0]);
        $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root', 'scheduled_task_success_webhook_notifications' => true]);
        $quiet = Team::factory()->create(['id' => 5]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => 0])->id]);
        foreach ([0 => 'root', 1 => 'deploy', 2 => 'root', 3 => 'root'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        DB::table('server_settings')->where('server_id', 2)->update(['is_swarm_manager' => true]);
        DB::table('servers')->where('id', 3)->update(['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])]);
        $docker = fn (int $server): int => StandaloneDocker::where('server_id', $server)->value('id') ?? StandaloneDocker::factory()->create(['server_id' => $server])->id;

        foreach ([1 => ['dockerfile', 0], 2 => ['dockercompose', 1], 3 => ['dockerfile', 2]] as $id => [$buildPack, $server]) {
            Application::factory()->create(['id' => $id, 'uuid' => "application-$id", 'build_pack' => $buildPack, 'environment_id' => $environment->id, 'destination_id' => $docker($server)]);
        }
        Application::find(1)->environment_variables()->create(['key' => 'APP_TOKEN', 'value' => 'hunter2-hunter2', 'is_preview' => false]);
        Service::factory()->create(['id' => 1, 'uuid' => 'service-1', 'server_id' => 1, 'environment_id' => $environment->id, 'destination_id' => $docker(1)]);
        foreach (['web' => 'running (healthy)', 'worker' => 'exited'] as $name => $status) {
            ServiceApplication::forceCreate(['service_id' => 1, 'uuid' => "part-$name", 'name' => $name, 'status' => $status]);
        }
        $part = ServiceDatabase::forceCreate(['service_id' => 1, 'uuid' => 'part-db', 'name' => 'db', 'status' => 'running (healthy)', 'image' => 'postgres:16']);

        foreach ([
            1 => ['application_id' => 1, 'command' => "echo 'héllo' && date", 'timeout' => 45],
            2 => ['application_id' => 2, 'container' => 'api'],
            3 => ['service_id' => 1, 'container' => 'web'],
            4 => ['application_id' => 1, 'use_shell' => false, 'command' => 'php artisan "do it" \'a b\' c\\ d ""'],
            5 => ['application_id' => 3],
            6 => ['application_id' => 1, 'use_shell' => false, 'command' => 'echo "open'],
            7 => [],
            8 => ['application_id' => 1, 'team_id' => 5],
        ] as $id => $values) {
            ScheduledTask::factory()->create(['id' => $id, 'uuid' => "task-$id", 'name' => "Task $id", 'team_id' => 0, ...$values]);
        }

        // Backup schedules that ran last on 2026-02-01, except for those with another date.
        foreach ([1 => 0, 2 => 3] as $id => $server) {
            StandalonePostgresql::create(['name' => "Shop $id", 'postgres_password' => 'secret', 'environment_id' => $environment->id, 'destination_id' => $docker($server), 'destination_type' => StandaloneDocker::class]);
            LocalPersistentVolume::forceCreate(['id' => 10 + $id, 'name' => "volume-$id", 'mount_path' => '/data', 'resource_type' => StandalonePostgresql::class, 'resource_id' => $id]);
        }
        LocalPersistentVolume::forceCreate(['id' => 13, 'name' => 'volume-3', 'mount_path' => '/data', 'resource_type' => ServiceDatabase::class, 'resource_id' => $part->id]);
        $postgres = ['database_type' => StandalonePostgresql::class, 'database_id' => 1];
        foreach ([1 => $postgres, 2 => [...$postgres, 'last_execution_at' => '2026-03-03 00:00:00'], 3 => [...$postgres, 'enabled' => false], 4 => [...$postgres, 'missing_backup_notification_days' => 0],
            5 => [...$postgres, 'database_id' => 2], 6 => [...$postgres, 'team_id' => $quiet->id], 7 => ['database_type' => ServiceDatabase::class, 'database_id' => $part->id, 'last_execution_at' => null], 8 => [...$postgres, 'last_execution_at' => null],
        ] as $id => $values) {
            ScheduledDatabaseBackup::forceCreate(['id' => $id, 'uuid' => "backup-$id", 'team_id' => 0, 'enabled' => true, 'frequency' => 'daily', 'missing_backup_notification_days' => 7, 'last_execution_at' => '2026-02-01 00:00:00', 'created_at' => '2026-01-01 00:00:00', ...$values]);
        }
        DB::table('scheduled_database_backup_executions')->insert(array_map(fn (int $day): array => ['uuid' => "execution-$day", 'scheduled_database_backup_id' => 8, 'status' => 'success', 'created_at' => "2026-02-0$day 00:00:00"], [2, 1]));
        foreach ([1 => 11, 2 => 12, 3 => 13, 4 => 404] as $id => $volume) {
            ScheduledVolumeBackup::forceCreate(['id' => $id, 'uuid' => "volume-backup-$id", 'team_id' => 0, 'enabled' => true, 'frequency' => 'daily', 'missing_backup_notification_days' => 7,
                'backupable_type' => LocalPersistentVolume::class, 'backupable_id' => $volume, 'created_at' => '2026-01-01 00:00:00']);
        }
        DB::table('scheduled_volume_backup_executions')->insert(['uuid' => 'volume-execution-1', 'scheduled_volume_backup_id' => 1, 'status' => 'success', 'created_at' => '2026-02-01 00:00:00']);
    },

    'cases' => [
        'runs a task in the only container' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1),
            'ssh' => [$one, ['match' => 'docker exec', 'stdout' => "done: hunter2-hunter2\n"]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($execution($result))->toMatchArray(['status' => 'success', 'message' => 'done: <REDACTED>', 'duration' => 0])
                ->and($queued($result))->toContain('TaskSuccess'),
        ],
        'hides remote secrets in the output of a task' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1),
            'before' => $remote,
            'ssh' => [$one, ['match' => 'docker exec', 'stdout' => "remote-secret-one second-line ops-secret-two {{vault.TOKEN}}\n"]],
            'http' => Vault::replies(),
            'outcome' => 'done',
            'check' => fn (array $result) => expect($execution($result)['message'])->toBe('<REDACTED> <REDACTED> <REDACTED> <REDACTED>'),
        ],
        'hides the reference when the secret manager refuses' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1),
            'before' => $remote,
            'ssh' => [$one, ['match' => 'docker exec', 'stderr' => "remote-secret-one {{vault.TOKEN}}\n", 'exit_code' => 1]],
            'http' => Vault::refusal(),
            'outcome' => 'failed',
        ],
        'ends the occurrence of a scheduled run' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1, 'occurrence-1'),
            'before' => $occurrence('enqueued', 1),
            'ssh' => [$one, ['match' => 'docker exec', 'stdout' => 'ok']],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows']['scheduled_job_deliveries']['removed'])->toHaveCount(1),
        ],
        'does not run an occurrence twice' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1, 'occurrence-1'),
            'before' => $occurrence('failed', 1),
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows'])->toBe([])->and($result['outside']['ssh'])->toBe([]),
        ],
        'skips the occurrence of a disabled task' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1, 'occurrence-1'),
            'before' => function () use ($occurrence, $task) {
                $occurrence('enqueued', 1)();
                $task(1, ['enabled' => false])();
            },
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows']['scheduled_job_deliveries']['changed'][1]['status'])->toBe(['enqueued', 'skipped']),
        ],
        'runs a disabled task on request' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1),
            'before' => $task(1, ['enabled' => false]),
            'ssh' => [$one],
            'outcome' => 'done',
        ],
        'skips the occurrence while another run holds the lock' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1, 'occurrence-1'),
            'before' => function () use ($occurrence) {
                $occurrence('enqueued', 1)();
                Cache::lock('laravel-queue-overlap:'.ScheduledTaskJob::class.':scheduled-task-1', 600)->get();
            },
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows']['scheduled_job_deliveries']['changed'][1]['status'])->toBe(['enqueued', 'skipped']),
        ],
        'fails with the error of the command' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1, 'occurrence-1'),
            'before' => $occurrence('enqueued', 1),
            'ssh' => [$one, ['match' => 'docker exec', 'stderr' => 'bad token hunter2-hunter2', 'exit_code' => 3]],
            'outcome' => 'failed',
            'check' => fn (array $result) => expect($execution($result))->toMatchArray(['status' => 'failed', 'message' => 'bad token <REDACTED>'])
                ->and($result['rows']['scheduled_job_deliveries']['changed'][1]['status'])->toBe(['enqueued', 'failed'])
                ->and($queued($result))->toContain('TaskFailed'),
        ],
        'does not repeat the failure notification in a streak' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1),
            'before' => function () use ($task, $throttled) {
                $task(1, ['consecutive_failures' => 3, 'failing_since' => '2026-03-04 01:00:00'])();
                $throttled('ScheduledTask', 1, TaskFailed::class);
            },
            'ssh' => [$one, ['match' => 'docker exec', 'exit_code' => 1]],
            'outcome' => 'failed',
            'check' => fn (array $result) => expect($result['rows']['scheduled_tasks']['changed'][1]['consecutive_failures'])->toBe([3, 4])
                ->and($queued($result))->not->toContain('TaskFailed'),
        ],
        'disables a task after ten failures in a day' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1),
            'before' => $task(1, ['consecutive_failures' => 9, 'failing_since' => '2026-03-03 05:06:07']),
            'ssh' => [$one, ['match' => 'docker exec', 'exit_code' => 1]],
            'outcome' => 'failed',
            'check' => fn (array $result) => expect($result['rows']['scheduled_tasks']['changed'][1]['enabled'])->toBe([true, false]),
        ],
        'keeps a task that fails for less than a day' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1),
            'before' => $task(1, ['consecutive_failures' => 9, 'failing_since' => '2026-03-03 05:06:08']),
            'ssh' => [$one, ['match' => 'docker exec', 'exit_code' => 1]],
            'outcome' => 'failed',
            'check' => fn (array $result) => expect($result['rows']['scheduled_tasks']['changed'][1])->not->toHaveKey('enabled'),
        ],
        'tells the team that a task works again' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1),
            'before' => function () use ($task, $throttled) {
                $task(1, ['consecutive_failures' => 3, 'failing_since' => '2026-03-04 01:00:00'])();
                $throttled('ScheduledTask', 1, TaskFailed::class);
            },
            'ssh' => [$one, ['match' => 'docker exec', 'stdout' => 'ok']],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($queued($result))->toContain('ScheduledJobRecovered', 'task_recovered'),
        ],
        'runs in the serving container of a rolling update' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1),
            'ssh' => [$ps($container('a1', 'app-old', status: 'Up 2 days (unhealthy)', created: '2026-03-04 10:00:00 +0000 UTC'), $container('b2', 'app-1', created: '2026-03-01 10:00:00 +0000 UTC'), $container('c3', 'app-2'), $container('d4', 'app-pr', 'coolify.pullRequestId=7', created: '2026-03-04 11:00:00 +0000 UTC'), $container('e5', 'app-gone', state: 'exited')), ['match' => 'docker exec', 'stdout' => 'ok']],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain("exec 'app-2'"),
        ],
        'runs in a service of a Compose application with sudo' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(2),
            'ssh' => [$ps($container('a1', 'web-application-2', $service('web')), $container('b2', 'api-application-2-1', $service('api')), $container('c3', 'application-2-api-2', $service('api'))), ['match' => 'docker exec', 'stdout' => 'ok']],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain("sudo docker exec 'api-application-2-1'"),
        ],
        'fails without the container of the task' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(2),
            'ssh' => [$ps($container('a1', 'web-application-2', $service('web')), $container('b2', 'db-application-2', $service('db')))],
            'outcome' => 'failed',
            'check' => fn (array $result) => expect($execution($result)['message'])->toContain('No valid container was found'),
        ],
        'fails without a container name' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(2),
            'before' => $task(2, ['container' => null]),
            'ssh' => [$ps($container('a1', 'web-application-2', $service('web')), $container('b2', 'db-application-2', $service('db')))],
            'outcome' => 'failed',
            'check' => fn (array $result) => expect($execution($result)['message'])->toContain('More than one container'),
        ],
        'runs in a part of a service' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(3),
            'ssh' => [['match' => 'docker exec', 'stdout' => 'ok']],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain("sudo docker exec 'web-service-1'"),
        ],
        'runs a command without a shell' => ['job' => ScheduledTaskJob::class, 'args' => $run(4), 'ssh' => [$one, ['match' => 'docker exec', 'stdout' => 'ok']], 'outcome' => 'done'],
        'fails with an open quote' => ['job' => ScheduledTaskJob::class, 'args' => $run(6), 'ssh' => [$one], 'outcome' => 'failed'],
        'skips a stopped application' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1),
            'ssh' => [$ps($container('a1', 'app-1', state: 'exited'))],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($execution($result)['status'])->toBe('skipped'),
        ],
        'skips an application on a swarm' => ['job' => ScheduledTaskJob::class, 'args' => $run(5), 'outcome' => 'done'],
        'fails without a resource' => ['job' => ScheduledTaskJob::class, 'args' => $run(7), 'outcome' => 'failed'],
        'fails when the server does not answer' => ['job' => ScheduledTaskJob::class, 'args' => $run(1), 'ssh' => [['match' => 'docker ps', 'stderr' => 'Cannot connect to the Docker daemon', 'exit_code' => 1]], 'outcome' => 'failed'],
        'fails for a team without channels' => ['job' => ScheduledTaskJob::class, 'args' => $run(8), 'ssh' => [$one, ['match' => 'docker exec', 'exit_code' => 1]], 'outcome' => 'failed'],
        // The worker of Laravel would end the test process at the timeout, which is 120 seconds longer than the one of the task.
        'ends the execution after a worker timeout' => [
            'job' => ScheduledTaskJob::class,
            'args' => $run(1, 'occurrence-1'),
            'runtimes' => ['go'],
            'before' => function () use ($occurrence, $task) {
                $occurrence('enqueued', 1)();
                $task(1, ['timeout' => -118])();
            },
            'ssh' => [$one, ['match' => 'docker exec', 'delay_ms' => 20000]],
            'outcome' => 'failed',
            'check' => fn (array $result) => expect($execution($result))->toMatchArray(['status' => 'failed', 'finished_at' => '2026-03-04T05:06:07', 'message' => 'Job permanently failed after 1 attempts: App\\Jobs\\ScheduledTaskJob has timed out.'])
                ->and($result['rows']['scheduled_job_deliveries']['changed'][1]['status'])->toBe(['enqueued', 'failed'])
                ->and($result['rows']['scheduled_tasks']['changed'][1]['consecutive_failures'])->toBe([0, 1])
                ->and($queued($result))->toContain('TaskFailed'),
        ],

        'reports missing database backups' => [
            'job' => CheckMissingDatabaseBackupsJob::class,
            'outcome' => 'done',
            'check' => fn (array $result) => expect(array_column($result['rows']['notification_throttles']['added'], 'notifiable_id'))->toBe([1, 7, 8]),
        ],
        'reports a missing database backup once for each period' => [
            'job' => CheckMissingDatabaseBackupsJob::class,
            'before' => function () use ($throttled) {
                $throttled('ScheduledDatabaseBackup', 1, BackupMissing::class, '2026-02-10 00:00:00');
                $throttled('ScheduledDatabaseBackup', 8, BackupMissing::class, '2026-02-01 00:00:00');
            },
            'outcome' => 'done',
            'check' => fn (array $result) => expect(array_keys($result['rows']['notification_throttles']['changed']))->toBe([2]),
        ],
        'reports missing volume backups' => [
            'job' => CheckMissingVolumeBackupsJob::class,
            'outcome' => 'done',
            'check' => fn (array $result) => expect(array_column($result['rows']['notification_throttles']['added'], 'notifiable_id'))->toBe([1, 3, 4]),
        ],
        'checks missing backups once at a time' => [
            'job' => CheckMissingVolumeBackupsJob::class,
            'before' => fn () => Cache::lock('laravel_unique_job:'.CheckMissingVolumeBackupsJob::class.':', 600)->get(),
            'outcome' => 'dropped',
        ],
    ],
];
