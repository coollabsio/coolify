<?php

use App\Jobs\ScheduledJobManager;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledJobDelivery;
use App\Models\ScheduledTask;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Redis;

$table = ['backups' => 'scheduled_database_backups', 'tasks' => 'scheduled_tasks', 'volume-backups' => 'scheduled_volume_backups'];
$all = fn (Closure ...$steps): Closure => function () use ($steps) {
    array_walk($steps, fn (Closure $step) => $step());
};
$set = fn (string $table, int $id, array $values, string $key = 'id'): Closure => fn () => DB::table($table)->where($key, $id)->update($values);
// Enable one schedule of a type, so that the case shows what happens to it.
$only = fn (string $type, int $id, array $values = []): Closure => fn () => DB::table($table[$type])->where('id', $id)->update(['enabled' => true, 'frequency' => '* * * * *', ...$values]);
$run = fn (?string $type, ?Closure $before = null, array $more = []): array => ['job' => ScheduledJobManager::class, 'args' => ['type' => $type], 'before' => $before, 'outcome' => 'done',
    'cache' => ['scheduled-job-manager:heartbeat', 'scheduled-job-manager'.($type ? ":$type" : '').':last-started-at'], ...$more];
$occurrence = fn (string $type, string $key, int $resource, array $values = []): Closure => fn () => ScheduledJobDelivery::forceCreate(['uuid' => "occurrence-$key-$resource", 'schedule_key' => "$key:$resource",
    'scheduled_for' => now()->subHours(3), 'job_type' => $type, 'resource_id' => $resource, 'payload' => [], 'status' => 'enqueued', 'enqueued_at' => now()->subMinutes(61), 'created_at' => now()->subMinutes(62), 'updated_at' => now()->subMinutes(61), ...$values]);
$state = fn (string $key, mixed $last): Closure => fn () => DB::table('scheduled_job_states')->insert(['uuid' => "state-$key", 'schedule_key' => $key, 'last_scheduled_for' => $last, 'created_at' => '2026-03-01 00:00:00', 'updated_at' => '2026-03-01 00:00:00']);
$cloud = fn (?bool $paid): Closure => function () use ($paid) {
    config(['constants.coolify.self_hosted' => false]);
    if ($paid !== null) {
        DB::table('subscriptions')->insert(['team_id' => 5, 'stripe_invoice_paid' => $paid, 'created_at' => now(), 'updated_at' => now()]);
    }
};
$onCloud = ['env' => ['SELF_HOSTED' => 'false']];
$execution = fn (int $id, int $backup, array $values): Closure => fn () => ScheduledVolumeBackupExecution::forceCreate(['id' => $id, 'uuid' => "execution-$id", 'scheduled_volume_backup_id' => $backup, 'status' => 'failed', 'filename' => "/data/$id.tar.gz", 'created_at' => now()->subHour(), ...$values]);

$json = fn (array $result): string => json_encode($result['queued'], JSON_UNESCAPED_SLASHES);
$starts = fn (string ...$jobs): Closure => function (array $result) use ($jobs, $json) {
    preg_match_all('/App\\\\+Jobs\\\\+(\w+)"/', $json($result), $found);
    $names = array_values(array_unique($found[1]));
    sort($names);
    sort($jobs);
    expect($names)->toBe($jobs);
};
$deliveries = fn (int $count): Closure => fn (array $result) => expect($result['rows']['scheduled_job_deliveries']['added'] ?? [])->toHaveCount($count);
// The occurrence counts as handled, and no job starts.
$skipped = fn (array $result) => expect($result['rows']['scheduled_job_states']['added'] ?? [])->toHaveCount(1)->and($result['rows'])->not->toHaveKey('scheduled_job_deliveries')->and($result['queued'])->toBe([]);
$nothing = fn (array $result) => expect($result['rows'])->toBe([])->and($result['queued'])->toBe([]);

return [
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
        foreach ([0, 5] as $id) {
            $team = Team::factory()->create(['id' => $id, 'name' => "Team $id"]);
            $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root', 'backup_failure_webhook_notifications' => true, 'scheduled_task_failure_webhook_notifications' => true, 'docker_cleanup_failure_webhook_notifications' => $id === 0]);
        }
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => 0])->id]);
        foreach ([0 => 0, 1 => 5, 2 => 0] as $id => $team) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server-$id", 'team_id' => $team, 'user' => $id ? 'deploy' : 'root', 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'server_timezone' => 'UTC', 'docker_cleanup_frequency' => '0 0 1 1 *']);
        $docker = fn (int $server): int => StandaloneDocker::where('server_id', $server)->value('id') ?? StandaloneDocker::factory()->create(['server_id' => $server])->id;

        foreach ([1 => 0, 2 => 1] as $id => $server) {
            StandalonePostgresql::forceCreate(['id' => $id, 'uuid' => "database-$id", 'name' => "Shop $id", 'postgres_password' => 'secret', 'environment_id' => $environment->id, 'destination_id' => $docker($server), 'destination_type' => StandaloneDocker::class]);
            Application::factory()->create(['id' => $id, 'uuid' => "application-$id", 'name' => "App $id", 'status' => 'running:healthy', 'build_pack' => 'dockerfile', 'environment_id' => $environment->id, 'destination_id' => $docker($server)]);
        }
        Service::factory()->create(['id' => 1, 'uuid' => 'service-1', 'name' => 'Service', 'server_id' => 1, 'environment_id' => $environment->id, 'destination_id' => $docker(1)]);
        ServiceApplication::forceCreate(['id' => 1, 'service_id' => 1, 'uuid' => 'part-web', 'name' => 'web', 'status' => 'running (healthy)']);
        ServiceDatabase::forceCreate(['id' => 1, 'service_id' => 1, 'uuid' => 'part-db', 'name' => 'db', 'status' => 'running (healthy)', 'image' => 'postgres:16']);
        ServiceDatabase::forceCreate(['id' => 2, 'service_id' => null, 'application_id' => 1, 'uuid' => 'part-app-db', 'name' => 'app-db', 'status' => 'running', 'image' => 'postgres:16']);

        foreach ([1 => [StandalonePostgresql::class, 1], 2 => [StandalonePostgresql::class, 2], 3 => [ServiceDatabase::class, 1], 4 => [ServiceDatabase::class, 2], 5 => [StandalonePostgresql::class, 99]] as $id => [$class, $database]) {
            ScheduledDatabaseBackup::forceCreate(['id' => $id, 'uuid' => "backup-$id", 'team_id' => $id === 2 ? 5 : 0, 'enabled' => false, 'save_s3' => false, 'frequency' => 'daily', 'databases_to_backup' => 'shop', 'database_type' => $class, 'database_id' => $database]);
        }
        foreach ([1 => ['application_id' => 1], 2 => ['application_id' => 2], 3 => ['service_id' => 1], 4 => []] as $id => $values) {
            ScheduledTask::forceCreate(['id' => $id, 'uuid' => "task-$id", 'name' => "Task $id", 'command' => 'true', 'enabled' => false, 'frequency' => 'daily', 'team_id' => 0, ...$values]);
        }
        foreach ([11 => [Application::class, 1], 12 => [ServiceApplication::class, 1], 13 => [Application::class, 99], 15 => [Application::class, 2]] as $id => [$class, $resource]) {
            LocalPersistentVolume::forceCreate(['id' => $id, 'uuid' => "volume-$id", 'name' => "data-$id", 'mount_path' => '/data', 'resource_type' => $class, 'resource_id' => $resource]);
        }
        DB::table('local_file_volumes')->insert(['id' => 14, 'uuid' => 'directory-14', 'fs_path' => '/srv/files', 'fs_path_hash' => hash('sha256', '/srv/files'), 'mount_path' => '/files', 'is_directory' => true, 'resource_type' => ServiceDatabase::class, 'resource_id' => 1, 'created_at' => now(), 'updated_at' => now()]);
        foreach ([1 => 11, 2 => 12, 3 => 13, 4 => 14, 5 => 15, 6 => 99] as $id => $volume) {
            ScheduledVolumeBackup::forceCreate(['id' => $id, 'uuid' => "volume-backup-$id", 'team_id' => $id === 5 ? 5 : 0, 'enabled' => false, 'save_s3' => false, 'frequency' => 'daily', 'backupable_type' => $id === 4 ? LocalFileVolume::class : LocalPersistentVolume::class, 'backupable_id' => $volume]);
        }
    },

    'cases' => [
        'has nothing to start' => $run(null, null, ['check' => $nothing]),
        'starts all types in turn' => $run(null, $all($only('backups', 1), $only('backups', 2), $only('backups', 3), $only('backups', 4), $only('tasks', 1), $only('tasks', 2), $only('tasks', 3), $only('volume-backups', 1), $only('volume-backups', 2), $only('volume-backups', 4), $set('server_settings', 0, ['docker_cleanup_frequency' => '* * * * *', 'delete_unused_volumes' => true], 'server_id')),
            ['check' => $starts('DatabaseBackupJob', 'ScheduledTaskJob', 'VolumeBackupJob', 'DockerCleanupJob')]),
        'starts only backups' => $run('backups', $all($only('backups', 1), $only('tasks', 1), $only('volume-backups', 1)), ['check' => $starts('DatabaseBackupJob')]),
        'starts only tasks' => $run('tasks', $all($only('backups', 1), $only('tasks', 1), $only('volume-backups', 1)), ['check' => $starts('ScheduledTaskJob')]),
        'starts only volume backups' => $run('volume-backups', $all($only('backups', 1), $only('tasks', 1), $only('volume-backups', 1)), ['check' => $starts('VolumeBackupJob')]),
        'starts only Docker cleanups' => $run('docker-cleanups', $all($only('backups', 1), $set('server_settings', 1, ['docker_cleanup_frequency' => '*/2 * * * *'], 'server_id')), ['check' => $starts('DockerCleanupJob')]),
        'fails for an unknown type' => $run('coffee', null, ['outcome' => 'failed', 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['queued'])->toBe([])]),

        // Due times.
        'runs once when the scheduler was late' => $run('backups', $only('backups', 1, ['frequency' => '*/5 * * * *']), ['check' => $deliveries(1)]),
        'does not run the same time twice' => $run('backups', $all($only('backups', 1, ['frequency' => '*/5 * * * *']), $state('scheduled-backup:1', '2026-03-04 05:05:00')), ['check' => $nothing]),
        'runs the next time' => $run('backups', $all($only('backups', 1, ['frequency' => '*/5 * * * *']), $state('scheduled-backup:1', '2026-03-04 05:00:00')), ['check' => $deliveries(1)]),
        'runs at the start of the catch-up window' => $run('tasks', $only('tasks', 1, ['frequency' => '57 4 * * *']), ['check' => $deliveries(1)]),
        'does not run a time before the catch-up window' => $run('tasks', $only('tasks', 1, ['frequency' => '56 4 * * *']), ['check' => $nothing]),
        'uses the time zone of the server' => $run('tasks', $all($only('tasks', 1, ['frequency' => '5 6 * * *']), $only('tasks', 2, ['frequency' => '5 6 * * *']), $set('server_settings', 0, ['server_timezone' => 'Europe/Berlin'], 'server_id')), ['check' => $deliveries(1)]),
        'uses UTC for an unknown time zone' => $run('tasks', $all($only('tasks', 1, ['frequency' => '5 5 * * *']), $set('server_settings', 0, ['server_timezone' => 'Mars/Olympus'], 'server_id')), ['check' => $deliveries(1)]),
        'uses the names of frequencies' => $run('tasks', $all($only('tasks', 1, ['frequency' => 'hourly']), $only('tasks', 2, ['frequency' => 'every_minute'])), ['check' => $deliveries(2)]),
        'starts the others when one frequency is invalid' => $run('tasks', $all($only('tasks', 1, ['frequency' => 'sometimes']), $only('tasks', 2)), ['check' => $deliveries(1)]),
        'reads more than one page' => $run('tasks', function () {
            DB::table('scheduled_tasks')->insert(array_map(fn (int $id): array => ['id' => $id, 'uuid' => "task-$id", 'name' => "Task $id", 'command' => 'true', 'frequency' => $id % 50 ? '0 0 1 1 *' : '* * * * *', 'enabled' => true, 'team_id' => 0, 'application_id' => 1], range(100, 350)));
        }, ['check' => $deliveries(6)]),

        // Skipped occurrences.
        'skips a backup of a server that is not reachable' => $run('backups', $all($only('backups', 1), $set('server_settings', 0, ['is_reachable' => false], 'server_id')), ['check' => $skipped]),
        'skips a task of a disabled server' => $run('tasks', $all($only('tasks', 1), $set('server_settings', 0, ['force_disabled' => true], 'server_id')), ['check' => $skipped]),
        'skips a volume backup of a server without an address' => $run('volume-backups', $all($only('volume-backups', 1), $set('servers', 0, ['ip' => '1.2.3.4'])), ['check' => $skipped]),
        'skips a Docker cleanup of a server that is not usable' => $run('docker-cleanups', $set('server_settings', 0, ['docker_cleanup_frequency' => '* * * * *', 'is_usable' => false], 'server_id'), ['check' => $skipped]),
        'ignores a Docker cleanup of a server without an address' => $run('docker-cleanups', $all($set('server_settings', 0, ['docker_cleanup_frequency' => '* * * * *'], 'server_id'), $set('servers', 0, ['ip' => '0.0.0.0'])), ['check' => $nothing]),
        'skips a task of a stopped application' => $run('tasks', $all($only('tasks', 1), $set('applications', 1, ['status' => 'exited:unhealthy'])), ['check' => $skipped]),
        'skips a task of a stopped service' => $run('tasks', $all($only('tasks', 3), $set('service_applications', 1, ['status' => 'exited']), $set('service_databases', 1, ['status' => 'exited'])), ['check' => $skipped]),
        'ignores the parts of a service that do not count' => $run('tasks', $all($only('tasks', 3), $set('service_applications', 1, ['status' => 'exited', 'exclude_from_status' => true]), fn () => ServiceApplication::forceCreate(['id' => 2, 'service_id' => 1, 'uuid' => 'part-old', 'name' => 'old', 'status' => 'exited', 'is_removed_from_compose' => true])), ['check' => $deliveries(1)]),
        'skips a task of a service that starts' => $run('tasks', $all($only('tasks', 3), fn () => DB::table('activity_log')->insert(['description' => '[]', 'log_name' => 'default', 'event' => 'event', 'created_at' => now(), 'updated_at' => now(),
            'properties' => json_encode(['type_uuid' => 'service-1', 'team_id' => 0, 'status' => 'in_progress'])])), ['check' => $skipped]),

        // Resources that are gone.
        'deletes the backup of a deleted database' => $run('backups', $only('backups', 5, ['frequency' => 'yearly']), ['check' => fn (array $result) => expect($result['rows']['scheduled_database_backups']['removed'])->toBe([5])]),
        'keeps the backup while its database is being deleted' => $run('backups', $all($only('backups', 1), $set('standalone_postgresqls', 1, ['deleted_at' => now()])), ['check' => $nothing]),
        'keeps the backup while its service is being deleted' => $run('backups', $all($only('backups', 3), $set('services', 1, ['deleted_at' => now()])), ['check' => $nothing]),
        'deletes the backup of a database without a server' => $run('backups', $all($only('backups', 1), $set('servers', 0, ['deleted_at' => now()])), ['check' => fn (array $result) => expect($result['rows']['scheduled_database_backups']['removed'])->toBe([1])]),
        'deletes a task without a resource' => $run('tasks', $all($only('tasks', 4), $only('tasks', 1), $set('applications', 1, ['deleted_at' => now()])), ['check' => fn (array $result) => expect($result['rows']['scheduled_tasks']['removed'])->toBe([1, 4])]),
        'cleans up a volume backup without its volume' => $run('volume-backups', $only('volume-backups', 6, ['frequency' => 'yearly']), ['cache' => ['scheduled-volume-backup-cleanup-dispatched:6'], 'check' => fn (array $result) => expect($json($result))->toContain('DeleteScheduledVolumeBackup')->and($result['rows'])->toBe([])]),
        'cleans up a volume backup once in an hour' => $run('volume-backups', $all($only('volume-backups', 6), fn () => Cache::put('scheduled-volume-backup-cleanup-dispatched:6', true, 60)), ['check' => $nothing]),
        'keeps a volume backup without a server' => $run('volume-backups', $only('volume-backups', 3), ['check' => $nothing]),

        // Recovery of volume backups.
        'recovers volume backups' => $run('volume-backups', $all($execution(1, 1, ['s3_cleanup_pending' => true]), $execution(2, 2, ['stop_recovery_pending' => true]), $execution(3, 1, ['s3_cleanup_pending' => true, 'recovery_needs_attention' => true]), $execution(4, 1, [])),
            ['cache' => ['volume-backup-recovery-dispatched:1', 'volume-backup-recovery-dispatched:2', 'volume-backup-recovery-dispatched:3'], 'check' => $starts('VolumeBackupRecoveryJob')]),
        'recovers a volume backup once in five minutes' => $run('volume-backups', $all($execution(1, 1, ['s3_cleanup_pending' => true]), fn () => Cache::put('volume-backup-recovery-dispatched:1', true, 60)), ['check' => $nothing]),
        'starts no container on a server that is not reachable' => $run('volume-backups', $all($execution(1, 1, ['stop_recovery_pending' => true]), $execution(2, 1, ['s3_cleanup_pending' => true]), $set('server_settings', 0, ['is_reachable' => false], 'server_id')), ['cache' => ['volume-backup-recovery-dispatched:1', 'volume-backup-recovery-dispatched:2'], 'check' => $starts('VolumeBackupRecoveryJob')]),
        'starts no volume backup before the recovery' => $run('volume-backups', $all($only('volume-backups', 1), $execution(1, 1, ['stop_recovery_pending' => true])), ['check' => $starts('VolumeBackupRecoveryJob')]),
        'recovers at most 100 volume backups' => $run('volume-backups', function () {
            DB::table('scheduled_volume_backup_executions')->insert(array_map(fn (int $id): array => ['id' => $id, 'uuid' => "execution-$id", 'scheduled_volume_backup_id' => 1, 'status' => 'failed', 's3_cleanup_pending' => true, 'created_at' => now(), 'updated_at' => now()], range(1, 130)));
        }, ['cache' => ['volume-backup-recovery-dispatched:100', 'volume-backup-recovery-dispatched:101'], 'check' => fn (array $result) => expect($result['cache']['volume-backup-recovery-dispatched:101'][0])->toBeNull()->and($result['cache']['volume-backup-recovery-dispatched:100'][0])->toBeTrue()]),

        // Docker cleanups that lost their worker.
        'ends interrupted Docker cleanups' => $run('docker-cleanups', fn () => DB::table('docker_cleanup_executions')->insert(array_map(fn (array $row): array => ['uuid' => "cleanup-{$row[0]}", 'id' => $row[0], 'server_id' => $row[1], 'status' => $row[2], 'created_at' => now()->subSeconds($row[3]), 'updated_at' => now()->subSeconds($row[3])],
            [[1, 0, 'running', 661], [2, 1, 'running', 5000], [3, 0, 'running', 660], [4, 0, 'success', 5000]])), ['check' => fn (array $result) => expect(array_keys($result['rows']['docker_cleanup_executions']['changed']))->toBe([1, 2])]),
        'ends an interrupted Docker cleanup of a deleted server' => $run('docker-cleanups', $all($set('servers', 2, ['deleted_at' => now()]), fn () => DB::table('docker_cleanup_executions')->insert(['uuid' => 'cleanup-1', 'id' => 1, 'server_id' => 2, 'status' => 'running', 'created_at' => now()->subHour(), 'updated_at' => now()])), ['check' => fn (array $result) => expect($json($result))->not->toContain('DockerCleanupFailed')]),

        // Occurrences whose job did not start.
        'runs a lost backup late' => $run('backups', $occurrence('database-backup', 'scheduled-backup', 1), ['check' => $starts('DatabaseBackupJob')]),
        'runs a lost volume backup late' => $run(null, $occurrence('volume-backup', 'scheduled-volume-backup', 1), ['check' => $starts('VolumeBackupJob')]),
        'waits an hour for a lost backup' => $run('backups', $occurrence('database-backup', 'scheduled-backup', 1, ['enqueued_at' => now()->subMinutes(60)]), ['check' => $nothing]),
        'reports a lost backup after a newer one' => $run('backups', $all($occurrence('database-backup', 'scheduled-backup', 1), $state('scheduled-backup:1', '2026-03-04 03:00:00')), ['check' => fn (array $result) => expect($json($result))->toContain('BackupFailed')->and($result['rows']['scheduled_database_backup_executions']['added'])->toHaveCount(1)]),
        'reports a lost backup after a day' => $run('backups', $all($occurrence('database-backup', 'scheduled-backup', 1, ['scheduled_for' => '2026-03-03 05:06:06']), $set('scheduled_database_backups', 1, ['databases_to_backup' => str_repeat('é', 251)])), ['check' => fn (array $result) => expect($json($result))->toContain('BackupFailed')]),
        'reports a lost backup of all databases' => $run('backups', $all($occurrence('database-backup', 'scheduled-backup', 1, ['scheduled_for' => '2026-03-01 00:00:00']), $set('scheduled_database_backups', 1, ['dump_all' => true])), ['check' => fn (array $result) => expect($json($result))->toContain('BackupFailed')]),
        'reports a lost backup without a database name' => $run('backups', $all($occurrence('database-backup', 'scheduled-backup', 1, ['scheduled_for' => '2026-03-01 00:00:00']), $set('scheduled_database_backups', 1, ['databases_to_backup' => null])), ['check' => fn (array $result) => expect($json($result))->toContain('BackupFailed')]),
        'reports a lost volume backup' => $run('volume-backups', $all($occurrence('volume-backup', 'scheduled-volume-backup', 1, ['scheduled_for' => '2026-03-01 00:00:00'])), ['check' => fn (array $result) => expect($json($result))->toContain('BackupFailed')]),
        'reports a lost task' => $run('tasks', $occurrence('scheduled-task', 'scheduled-task', 1), ['check' => fn (array $result) => expect($json($result))->toContain('TaskFailed')->and($result['rows']['notification_throttles']['added'])->toHaveCount(2)]),
        'reports a lost task once in an hour' => $run('tasks', $all($occurrence('scheduled-task', 'scheduled-task', 1), fn () => DB::table('notification_throttles')->insert(['notifiable_type' => ScheduledTask::class, 'notifiable_id' => 1, 'notification' => 'scheduled-occurrence-missed', 'sent_at' => now()->subMinutes(59)])), ['check' => fn (array $result) => expect($json($result))->not->toContain('TaskFailed')->and($result['rows']['scheduled_task_executions']['added'])->toHaveCount(1)]),
        'reports a lost Docker cleanup' => $run('docker-cleanups', $all($occurrence('docker-cleanup', 'docker-cleanup', 0), $occurrence('docker-cleanup', 'docker-cleanup', 1)), ['check' => fn (array $result) => expect($json($result))->toContain('DockerCleanupFailed')]),
        'ends lost occurrences without a resource' => $run(null, $all($occurrence('scheduled-task', 'scheduled-task', 77), $occurrence('docker-cleanup', 'docker-cleanup', 77), $occurrence('database-backup', 'scheduled-backup', 77), $occurrence('volume-backup', 'scheduled-volume-backup', 77, ['scheduled_for' => '2026-03-01 00:00:00'])),
            ['check' => fn (array $result) => expect($result['queued'])->toBe([])->and($result['rows']['scheduled_job_deliveries']['changed'])->toHaveCount(4)]),
        'does not recover occurrences of another type' => $run('tasks', $occurrence('database-backup', 'scheduled-backup', 1), ['check' => $nothing]),
        'publishes a pending occurrence again' => $run('tasks', $occurrence('scheduled-task', 'scheduled-task', 1, ['status' => 'pending', 'enqueued_at' => null, 'created_at' => now()->subMinutes(5)]), ['check' => $starts('ScheduledTaskJob')]),
        'publishes a pending Docker cleanup with its options' => $run(null, $occurrence('docker-cleanup', 'docker-cleanup', 0, ['status' => 'pending', 'enqueued_at' => null, 'created_at' => now()->subMinutes(5), 'payload' => ['delete_unused_volumes' => true, 'delete_unused_networks' => false]]), ['check' => $starts('DockerCleanupJob')]),
        'reports a task that stayed pending' => $run('tasks', $occurrence('scheduled-task', 'scheduled-task', 1, ['status' => 'pending', 'enqueued_at' => null]), ['check' => fn (array $result) => expect($json($result))->toContain('TaskFailed')]),
        'ends occurrences of a dead worker' => $run(null, $all($occurrence('scheduled-task', 'scheduled-task', 1, ['status' => 'claimed', 'claim_token' => 'a', 'started_at' => now()->subSeconds(40501)]), $occurrence('scheduled-task', 'scheduled-task', 2, ['status' => 'claimed', 'claim_token' => 'b', 'started_at' => now()->subSeconds(40500)])),
            ['check' => fn (array $result) => expect(array_keys($result['rows']['scheduled_job_deliveries']['changed']))->toBe([1])]),

        // Coolify Cloud.
        'starts schedules of a paid team' => $run(null, $all($cloud(true), $only('backups', 2), $only('tasks', 2), $only('volume-backups', 5), $set('server_settings', 1, ['docker_cleanup_frequency' => '* * * * *'], 'server_id')), [...$onCloud, 'check' => $deliveries(4)]),
        'skips schedules of an unpaid team' => $run(null, $all($cloud(false), $only('backups', 2), $only('tasks', 2), $only('volume-backups', 5), $set('server_settings', 1, ['docker_cleanup_frequency' => '* * * * *'], 'server_id')), [...$onCloud, 'check' => fn (array $result) => expect($result['rows']['scheduled_job_states']['added'])->toHaveCount(3)->and($result['queued'])->toBe([])]),
        'skips schedules of a team without a subscription' => $run(null, $all($cloud(null), $only('backups', 2), $only('volume-backups', 5)), [...$onCloud, 'check' => fn (array $result) => expect($result['queued'])->toBe([])]),
        'starts schedules of the root team' => $run(null, $all($cloud(null), $only('backups', 1), $only('volume-backups', 1), $set('server_settings', 0, ['docker_cleanup_frequency' => '* * * * *'], 'server_id')), [...$onCloud, 'check' => $deliveries(3)]),

        // Locks.
        'does not start twice' => $run('tasks', $all($only('tasks', 1), fn () => Cache::lock('laravel-queue-overlap:'.ScheduledJobManager::class.':scheduled-job-manager:tasks', 90)->get()), ['check' => $nothing]),
        'does not wait for another type' => $run('tasks', $all($only('tasks', 1), fn () => Cache::lock('laravel-queue-overlap:'.ScheduledJobManager::class.':scheduled-job-manager:backups', 90)->get()), ['check' => $deliveries(1)]),
        'removes a lock that never ends' => $run('tasks', $all($only('tasks', 1), fn () => Redis::connection('default')->set(config('cache.prefix').'laravel-queue-overlap:'.ScheduledJobManager::class.':scheduled-job-manager:tasks', 'gone')), ['check' => $deliveries(1)]),
    ],
];
