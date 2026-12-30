<?php

use App\Jobs\CleanupHelperContainersJob;
use App\Jobs\CleanupInstanceStuffsJob;
use App\Jobs\DeleteFileDownloadJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledTask;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use App\Notifications\Server\Unreachable;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

$deleted = ['match' => 'DELETE ', 'status' => 204];
$denied = ['match' => 'DELETE ', 'status' => 403, 'headers' => ['Content-Type' => 'application/xml'], 'body' => '<?xml version="1.0"?><Error><Code>AccessDenied</Code><Message>No</Message></Error>'];
// Go signs the same request without the additional headers of the AWS SDK.
$unsigned = function (array $result): array {
    foreach ($result['outside']['http'] as &$request) {
        $request['headers'] = array_diff_key($request['headers'] ?? [], array_flip(['amz-sdk-invocation-id', 'amz-sdk-request', 'authorization', 'user-agent', 'x-amz-date', 'x-amz-user-agent']));
    }

    return $result;
};
$download = fn (int $storage, string $key, array $more = []): array => ['job' => DeleteFileDownloadJob::class, 'args' => ['s3StorageId' => $storage, 'key' => $key], 'http' => [$deleted], 'outcome' => 'done', 'normalize' => $unsigned, ...$more];
$cleanup = fn (array $more = []): array => ['job' => CleanupInstanceStuffsJob::class, 'outcome' => 'done', 'normalize' => $unsigned, 'cache' => ['backup-retention-enforcement', 'notification-throttle-orphan-cleanup'], ...$more];
// Go also cleans the helper containers of the Coolify host.
$withoutHostCleanup = function (array $result) use ($unsigned): array {
    $result['queued'] = array_values(array_filter($result['queued'], fn (array $job): bool => $job['class'] !== CleanupHelperContainersJob::class || $job['args'] !== ['server' => 'Server:0']));

    return $unsigned($result);
};
$all = fn (Closure ...$steps): Closure => function () use ($steps) {
    array_walk($steps, fn (Closure $step) => $step());
};

// Older backups of a schedule, one for each day before the test time.
$history = fn (int $schedule, int $days, array $values = [], array $storages = []): Closure => function () use ($schedule, $days, $values, $storages) {
    foreach (range(1, $days) as $day) {
        $id = 100 * $schedule + $day;
        ScheduledDatabaseBackupExecution::forceCreate(['id' => $id, 'uuid' => "execution-$id", 'scheduled_database_backup_id' => $schedule, 'database_name' => 'shop', 'status' => 'success', 'size' => '1024',
            'filename' => "/data/coolify/backups/databases/day-$id.dmp", 'local_storage_deleted' => false, 'created_at' => now()->subDays($day), ...$values]);
        foreach ($storages as $storage) {
            DB::table('database_backup_s3_replicas')->insert(['execution_id' => $id, 's3_storage_id' => $storage, 's3_uploaded' => true, 's3_storage_deleted' => false, 'created_at' => now()->subDays($day)]);
        }
    }
};
$removed = fn (array $ids): Closure => fn (array $result) => expect($result['rows']['scheduled_database_backup_executions']['removed'] ?? [])->toBe($ids);

$deployment = fn (int $id, array $values = []): Closure => fn () => DB::table('application_deployment_queues')->insert(['id' => $id, 'deployment_uuid' => "deployment-$id", 'application_id' => '1', 'application_name' => 'App', 'server_id' => 1, 'server_name' => 'server-1',
    'status' => 'in_progress', 'horizon_job_id' => "job-$id", 'commit' => 'HEAD', 'pull_request_id' => 0, 'destination_id' => (string) StandaloneDocker::where('server_id', 1)->value('id'), 'created_at' => now()->subHours(3), 'updated_at' => now()->subSeconds(4201), ...$values]);
$status = fn (array $expected): Closure => fn (array $result) => expect(array_map(fn (array $row): string => $row['status'][1], $result['rows']['application_deployment_queues']['changed'] ?? []))->toBe($expected);
$throttle = fn (string $type, int $id): Closure => fn () => DB::table('notification_throttles')->insert(['notifiable_type' => $type, 'notifiable_id' => $id, 'notification' => Unreachable::class, 'sent_at' => now()]);
$invitation = fn (string $email, int $seconds): Closure => fn () => DB::table('team_invitations')->insert(['team_id' => 0, 'uuid' => "invitation-$email", 'email' => $email, 'role' => 'member', 'link' => 'x', 'created_at' => now()->subDays(3)->subSeconds($seconds)]);

return [
    // These jobs must change nothing.
    'idle' => [
        'does not delete another object',
        'has nothing to delete in a deleted storage',
        'does not start twice',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
        $team = Team::factory()->create(['id' => 0, 'name' => 'Root Team']);
        $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root', 'deployment_failure_webhook_notifications' => true]);
        User::factory()->create(['id' => 10, 'email' => 'member@example.com', 'email_verified_at' => now(), 'force_password_reset' => false]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => 0])->id]);
        foreach ([0 => 'root', 1 => 'deploy', 2 => 'root'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server-$id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'dynamic_timeout' => 3600]);
        DB::table('server_settings')->where('server_id', 2)->update(['dynamic_timeout' => 7200]);
        $docker = fn (int $server): int => StandaloneDocker::where('server_id', $server)->value('id') ?? StandaloneDocker::factory()->create(['server_id' => $server])->id;
        Application::factory()->create(['id' => 1, 'uuid' => 'application-1', 'name' => 'App', 'build_pack' => 'dockerfile', 'environment_id' => $environment->id, 'destination_id' => $docker(1)]);
        foreach ([1 => 0, 2 => 1] as $id => $server) {
            StandalonePostgresql::forceCreate(['id' => $id, 'uuid' => "database-$id", 'name' => "Shop $id", 'postgres_password' => 'secret', 'environment_id' => $environment->id, 'destination_id' => $docker($server), 'destination_type' => StandaloneDocker::class]);
            ScheduledDatabaseBackup::forceCreate(['id' => $id, 'uuid' => "backup-$id", 'team_id' => 0, 'enabled' => true, 'save_s3' => false, 'frequency' => 'daily', 'databases_to_backup' => 'shop', 'database_type' => StandalonePostgresql::class, 'database_id' => $id, 'database_backup_retention_amount_locally' => 2]);
        }
        ScheduledTask::forceCreate(['id' => 1, 'uuid' => 'task-1', 'name' => 'Task', 'command' => 'true', 'frequency' => 'daily', 'team_id' => 0, 'application_id' => 1]);
        foreach ([1 => [], 2 => ['use_path_style_endpoint' => false]] as $id => $values) {
            S3Storage::forceCreate(['id' => $id, 'uuid' => "s3-$id", 'name' => "Storage $id", 'region' => 'eu-central-1', 'key' => "s3-key-$id", 'secret' => "s3-secret-$id", 'bucket' => 'bucket', 'endpoint' => 'http://s3.example.com', 'team_id' => 0, 'is_usable' => true, ...$values]);
        }
    },

    'cases' => [
        'deletes a file download' => $download(1, 'coolify-file-downloads/one/my file+(1).txt', ['check' => fn (array $result) => expect($result['outside']['http'])->toHaveCount(1)]),
        'deletes a file download from a bucket in the host name' => $download(2, 'coolify-file-downloads/one/file.txt', ['check' => fn (array $result) => expect($result['outside']['http'])->toHaveCount(1)]),
        'does not delete another object' => $download(1, 'data/coolify/backups/databases/one.dmp', ['check' => fn (array $result) => expect($result['outside']['http'])->toBe([])]),
        'has nothing to delete in a deleted storage' => $download(9, 'coolify-file-downloads/one/file.txt', ['check' => fn (array $result) => expect($result['outside']['http'])->toBe([])]),
        'ignores a storage that keeps the download' => $download(1, 'coolify-file-downloads/one/file.txt', ['http' => [$denied], 'check' => fn (array $result) => expect($result['outside']['http'])->toHaveCount(1)]),

        'has nothing to clean up' => $cleanup(['check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        'deletes expired invitations' => $cleanup(['before' => $all($invitation('new@example.com', 1), $invitation('member@example.com', 60), $invitation('later@example.com', 0)), 'check' => fn (array $result) => expect($result['rows']['team_invitations']['removed'])->toHaveCount(2)]),
        'deletes the unused account of an expired invitation' => $cleanup(['before' => $all($invitation('unused@example.com', 1), $invitation('invited@example.com', 1), $invitation('joined@example.com', 1), function () {
            foreach (['unused', 'invited', 'joined'] as $i => $name) {
                User::factory()->create(['id' => 20 + $i, 'email' => "$name@example.com", 'email_verified_at' => null, 'force_password_reset' => true]);
            }
            Team::factory()->create(['id' => 7, 'personal_team' => false])->members()->attach(22, ['role' => 'member']);
            DB::table('team_invitations')->insert(['team_id' => 7, 'uuid' => 'invitation-of-another-team', 'email' => 'invited@example.com', 'role' => 'member', 'link' => 'x', 'created_at' => now()]);
        }), 'check' => fn (array $result) => expect($result['rows']['team_invitations']['removed'])->toHaveCount(3)->and($result['rows']['users']['removed'])->toBe([20])]),
        'forgets expired changes of an email' => $cleanup(['before' => function () {
            foreach ([11 => now()->subSecond(), 12 => now(), 13 => null] as $id => $expires) {
                User::factory()->create(['id' => $id, 'email' => "user-$id@example.com"]);
                DB::table('users')->where('id', $id)->update(['pending_email' => "new-$id@example.com", 'email_change_code' => '123456', 'email_change_code_expires_at' => $expires]);
            }
        }, 'check' => fn (array $result) => expect(array_keys($result['rows']['users']['changed']))->toBe([11])]),

        'applies the retention of all enabled backups' => $cleanup(['before' => $all($history(1, 3), $history(2, 4)), 'check' => $removed([103, 203, 204])]),
        'ignores a disabled backup' => $cleanup(['before' => $all($history(1, 3), $history(2, 3), fn () => DB::table('scheduled_database_backups')->where('id', 1)->update(['enabled' => false])), 'check' => $removed([203])]),
        'applies the retention of the others when a server fails' => $cleanup(['before' => $all($history(1, 3), $history(2, 3)), 'ssh' => [['match' => 'day-103', 'stderr' => 'Read-only file system', 'exit_code' => 1]], 'check' => $removed([203])]),
        'applies the retention of a storage' => $cleanup(['before' => $all($history(1, 3, storages: [1]), fn () => DB::table('scheduled_database_backups')->where('id', 1)->update(['save_s3' => true, 's3_storage_id' => 1, 'database_backup_retention_amount_s3' => 1])), 'http' => [$deleted], 'check' => $removed([103])]),
        'applies the retention once in 30 minutes' => $cleanup(['before' => $all($history(1, 3), fn () => Cache::add('backup-retention-enforcement', true, 1200)), 'check' => $removed([])]),

        'deletes throttles without a subject' => $cleanup(['before' => $all($throttle(Server::class, 1), $throttle(Server::class, 9), $throttle(ScheduledTask::class, 1), $throttle(ScheduledTask::class, 2), $throttle(ScheduledDatabaseBackup::class, 7), $throttle(Server::class, 2), fn () => DB::table('servers')->where('id', 2)->update(['deleted_at' => now()])),
            'check' => fn (array $result) => expect($result['rows']['notification_throttles']['removed'])->toHaveCount(3)]),
        'deletes throttles of an unknown class' => $cleanup(['before' => $all($throttle('App\\Models\\Gone', 1), $throttle(Server::class, 1)), 'check' => fn (array $result) => expect($result['rows']['notification_throttles']['removed'])->toHaveCount(1)]),
        'deletes throttles once in an hour' => $cleanup(['before' => $all($throttle(Server::class, 9), fn () => Cache::add('notification-throttle-orphan-cleanup', true, 3000)), 'check' => fn (array $result) => expect($result['rows'])->toBe([])]),

        'fails the deployment of a stopped worker' => $cleanup(['before' => $deployment(1), 'check' => $status([1 => 'failed'])]),
        'starts the next deployment after a stopped worker' => $cleanup(['before' => $all($deployment(1), $deployment(2, ['status' => 'queued', 'horizon_job_id' => null, 'commit' => 'abc'])), 'check' => $status([1 => 'failed', 2 => 'in_progress'])]),
        'cleans the build server of a stopped worker' => $cleanup(['before' => $deployment(1, ['build_server_id' => 2, 'horizon_job_id' => null, 'horizon_job_worker' => 'host-1']), 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('CleanupHelperContainersJob')]),
        'fails the deployment of a stopped worker on the localhost server' => $cleanup(['before' => $deployment(1, ['server_id' => 0]), 'normalize' => $withoutHostCleanup, 'check' => $status([1 => 'failed'])]),
        'cleans the localhost server of a stopped worker' => $cleanup(['before' => $deployment(1, ['server_id' => 0]), 'runtimes' => ['go'], 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('CleanupHelperContainersJob', '"server":"Server:0"')]),
        'keeps the deployments that can still run' => $cleanup(['before' => $all($deployment(1, ['updated_at' => now()->subSeconds(4200)]), $deployment(2, ['server_id' => 2]), $deployment(3, ['horizon_job_id' => null]), $deployment(4, ['status' => 'finished'])), 'check' => $status([])]),
        'uses the timeout of the server' => $cleanup(['before' => $all($deployment(1, ['server_id' => 2, 'updated_at' => now()->subSeconds(7801)]), $deployment(2, ['server_id' => 9])), 'check' => $status([1 => 'failed', 2 => 'failed'])]),
        'does not start twice' => $cleanup(['before' => $all($deployment(1), fn () => Cache::lock('laravel-queue-overlap:'.CleanupInstanceStuffsJob::class.':cleanup-instance-stuffs', 60)->get()), 'check' => $status([])]),
    ],
];
