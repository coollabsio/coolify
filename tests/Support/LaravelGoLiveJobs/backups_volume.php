<?php

use App\Actions\Shared\DeleteScheduledVolumeBackup;
use App\Jobs\VolumeBackupJob;
use App\Jobs\VolumeBackupRecoveryJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledJobDelivery;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Notifications\VolumeBackup\BackupFailed;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

$run = fn (int $id, ?string $occurrence = null, ?string $execution = null): array => ['backup' => ['model' => 'ScheduledVolumeBackup', 'id' => $id], 'occurrenceUuid' => $occurrence, 'executionUuid' => $execution];
$set = fn (int $id, array $values): Closure => fn () => DB::table('scheduled_volume_backups')->where('id', $id)->update($values);
$all = fn (Closure ...$steps): Closure => function () use ($steps) {
    array_walk($steps, fn (Closure $step) => $step());
};
$occurrence = fn (string $status = 'enqueued'): Closure => fn () => ScheduledJobDelivery::create(['uuid' => 'occurrence-1', 'schedule_key' => 'volume-backup:1',
    'scheduled_for' => now()->startOfMinute(), 'job_type' => 'volume-backup', 'resource_id' => 1, 'payload' => [], 'status' => $status]);
$copies = fn (int ...$storages): Closure => function () use ($storages) {
    DB::table('scheduled_volume_backups')->where('id', 1)->update(['save_s3' => true, 's3_storage_id' => $storages[0]]);
    DB::table('scheduled_volume_backup_s3_storage')->insert(array_map(fn (int $id): array => ['scheduled_volume_backup_id' => 1, 's3_storage_id' => $id], $storages));
};
// Older backups of schedule 1, one for each day before the test time. A key is the number of days, and a value has more columns.
$history = fn (array $days): Closure => function () use ($days) {
    foreach ($days as $day => $values) {
        $copies = $values['copies'] ?? [];
        unset($values['copies']);
        $id = 100 + $day;
        ScheduledVolumeBackupExecution::forceCreate(['id' => $id, 'uuid' => "execution-$day", 'scheduled_volume_backup_id' => 1, 'status' => 'success', 'size' => 1024,
            'filename' => "/data/coolify/backups/volumes/old/day-$day.tar.gz", 'local_storage_deleted' => false, 'created_at' => now()->subDays($day), ...$values]);
        foreach ($copies as $storage => $uploaded) {
            DB::table('volume_backup_s3_replicas')->insert(['execution_id' => $id, 's3_storage_id' => $storage, 's3_uploaded' => $uploaded, 's3_storage_deleted' => false, 'created_at' => now()->subDays($day)]);
        }
    }
};
$gone = fn (int $storage): Closure => fn () => DB::table('s3_storages')->where('id', $storage)->delete();

$size = ['match' => 'du -b', 'stdout' => "4096\t/data\n"];
$bucket = ['match' => 'list-type=2', 'headers' => ['Content-Type' => 'application/xml'], 'body' => '<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>bucket</Name><KeyCount>0</KeyCount><IsTruncated>false</IsTruncated></ListBucketResult>'];
$deleted = ['match' => 'DELETE ', 'status' => 204];
$denied = fn (string $code): array => ['match' => 'DELETE ', 'status' => 403, 'headers' => ['Content-Type' => 'application/xml'], 'body' => "<?xml version=\"1.0\"?><Error><Code>$code</Code><Message>No</Message></Error>"];
// Go signs the same request without the additional headers of the AWS SDK.
$unsigned = function (array $result): array {
    foreach ($result['outside']['http'] as &$request) {
        $request['headers'] = array_diff_key($request['headers'] ?? [], array_flip(['amz-sdk-invocation-id', 'amz-sdk-request', 'authorization', 'user-agent', 'x-amz-date', 'x-amz-user-agent']));
    }

    return json_decode(preg_replace('/X-Amz-(Date|Signature|Credential|Expires)=[^&"\\\\]+/', 'X-Amz-$1=X', json_encode($result)), true);
};
$execution = fn (array $result): array => array_values($result['rows']['scheduled_volume_backup_executions']['added'] ?? [])[0];
$ssh = fn (array $result): string => json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES);
$queued = fn (array $result): string => json_encode($result['queued']);
$backup = fn (int $id, array $more = []): array => ['job' => VolumeBackupJob::class, 'args' => $run($id), 'ssh' => [$size], 'http' => [$bucket, $deleted], 'outcome' => 'done', 'normalize' => $unsigned,
    'check' => fn (array $result) => expect($execution($result))->toMatchArray(['status' => 'success', 'size' => 4096])->and($queued($result))->toContain('BackupSuccess'), ...$more];
$upload = fn (array $ssh = [], array $more = []): array => $backup(1, ['before' => $copies(1), 'ssh' => [...$ssh, $size], ...$more]);
$warned = fn (string $text): Closure => fn (array $result) => expect($execution($result))->toMatchArray(['status' => 'success', 'local_storage_deleted' => false])
    ->and($execution($result)['message'])->toContain($text)->and($queued($result))->toContain('BackupSuccess');
$failed = fn (string $text): Closure => fn (array $result) => expect($execution($result)['status'])->toBe('failed')->and($execution($result)['message'])->toContain($text)->and($queued($result))->toContain('BackupFailed');

$streams = $all($copies(1), $set(1, ['disable_local_backup' => true]));
$stream = fn (array $ssh = [], array $more = []): array => $backup(1, ['before' => $streams, 'ssh' => [...$ssh, ['match' => 'mc pipe', 'stdout' => "4096\n"]], ...$more]);
$using = ['match' => 'docker ps -q', 'stdout' => "aabbccddeeff\n001122334455\nnot-an-id\n"];
$stops = $set(1, ['stop_during_backup' => true]);

$pending = fn (array $values = [], array $replicas = [1 => null]): Closure => $history([1 => ['status' => 'failed', 'message' => 'It failed.', 's3_cleanup_pending' => true, 'copies' => $replicas, ...$values]]);
$stopped = ['s3_cleanup_pending' => false, 'stop_recovery_pending' => true];
$recover = fn (array $more = []): array => ['job' => VolumeBackupRecoveryJob::class, 'args' => ['execution' => ['model' => 'ScheduledVolumeBackupExecution', 'id' => 101]], 'before' => $pending(), 'http' => [$deleted], 'outcome' => 'done', 'normalize' => $unsigned, ...$more];
$recovery = fn (array $values): Closure => fn (array $result) => expect(array_map(fn (array $change) => $change[1], $result['rows']['scheduled_volume_backup_executions']['changed'][101]))->toMatchArray($values);

$delete = fn (Closure $before, array $more = []): array => ['job' => DeleteScheduledVolumeBackup::class, 'args' => ['backup' => ['model' => 'ScheduledVolumeBackup', 'id' => 1]], 'before' => $before, 'outcome' => 'done', 'normalize' => $unsigned, ...$more];
$noVolume = fn () => DB::table('local_persistent_volumes')->where('id', 11)->delete();

return [
    // These jobs must change nothing.
    'idle' => [
        'does not run an occurrence twice',
        'waits for a user after a failed recovery',
        'does nothing without a pending recovery',
        'does not recover during a backup',
        'keeps a schedule while its backup runs',
        'keeps a schedule whose archives are on an unknown server',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
        $team = Team::factory()->create(['id' => 0, 'name' => 'Root Team']);
        $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root', 'backup_success_webhook_notifications' => true, 'backup_failure_webhook_notifications' => true]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => 0])->id]);
        foreach ([0 => 'root', 1 => 'deploy'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'backup_compression_cpu_percentage' => 50]);
        $docker = fn (int $server): int => StandaloneDocker::where('server_id', $server)->value('id') ?? StandaloneDocker::factory()->create(['server_id' => $server])->id;

        StandalonePostgresql::forceCreate(['id' => 1, 'uuid' => 'database-1', 'name' => 'Shop DB', 'postgres_password' => 'secret', 'environment_id' => $environment->id, 'destination_id' => $docker(0), 'destination_type' => StandaloneDocker::class]);
        Application::factory()->create(['id' => 1, 'uuid' => 'application-1', 'name' => 'App', 'build_pack' => 'dockerfile', 'environment_id' => $environment->id, 'destination_id' => $docker(1)]);
        Service::factory()->create(['id' => 1, 'uuid' => 'service-1', 'name' => 'My Service', 'server_id' => 1, 'environment_id' => $environment->id, 'destination_id' => $docker(1),
            'docker_compose_raw' => "services:\n  web:\n    image: nginx\n    volumes:\n      - ./files:/files\n      - \${DATA:-/srv/data}:/data\n"]);
        ServiceApplication::forceCreate(['id' => 1, 'service_id' => 1, 'uuid' => 'part-web', 'name' => 'web']);

        $volume = fn (int $id, string $type, array $values): LocalPersistentVolume => LocalPersistentVolume::forceCreate(['id' => $id, 'uuid' => "volume-$id", 'name' => "Data_$id", 'mount_path' => '/data', 'resource_type' => $type, 'resource_id' => 1, ...$values]);
        $directory = fn (int $id, string $type, string $path, array $values = []) => DB::table('local_file_volumes')->insert(['id' => $id, 'uuid' => "directory-$id", 'fs_path' => $path, 'fs_path_hash' => hash('sha256', $path), 'mount_path' => '/files', 'is_directory' => true,
            'resource_type' => $type, 'resource_id' => 1, 'created_at' => now(), 'updated_at' => now(), ...$values]);
        $volume(11, StandalonePostgresql::class, []);
        $volume(12, ServiceApplication::class, []);
        $volume(13, Application::class, ['host_path' => "/srv/it's data"]);
        $directory(14, Application::class, './storage/app.d');
        $directory(15, Application::class, '/srv/files');
        $directory(16, ServiceApplication::class, './files');
        $directory(17, ServiceApplication::class, '${DATA:-/srv/data}', ['mount_path' => '/data']);
        $directory(18, Application::class, '/srv/file', ['is_directory' => false]);
        foreach ([1 => LocalPersistentVolume::class, 2 => LocalPersistentVolume::class, 3 => LocalPersistentVolume::class, 4 => LocalFileVolume::class, 5 => LocalFileVolume::class, 6 => LocalFileVolume::class, 7 => LocalFileVolume::class, 8 => LocalFileVolume::class, 9 => LocalPersistentVolume::class] as $id => $type) {
            ScheduledVolumeBackup::forceCreate(['id' => $id, 'uuid' => "backup-$id", 'team_id' => 0, 'enabled' => true, 'save_s3' => false, 'frequency' => 'daily', 'backupable_type' => $type, 'backupable_id' => 10 + $id]);
        }
        foreach ([1 => [], 2 => ['endpoint' => 'http://s3-two.example.com:9000', 'use_path_style_endpoint' => false], 3 => ['endpoint' => 'http://s3-three.example.com/storage/v1/s3']] as $id => $values) {
            S3Storage::forceCreate(['id' => $id, 'uuid' => "s3-$id", 'name' => "Storage $id", 'region' => 'eu-central-1', 'key' => "s3-key-$id", 'secret' => "s3-secret-$id", 'bucket' => 'bucket', 'endpoint' => 'http://s3.example.com', 'team_id' => 0, 'is_usable' => true, ...$values]);
        }
    },

    'cases' => [
        'backs up a volume' => $backup(1),
        'backs up a volume of a service with sudo' => $backup(2),
        'backs up a volume with a host path' => $backup(3),
        'backs up a directory in the application directory' => $backup(4, ['check' => fn (array $result) => expect($ssh($result))->toContain('/data/coolify/applications/application-1/storage/app.d')]),
        'backs up a directory' => $backup(5),
        'backs up a directory of the Compose file' => $backup(6),
        'backs up a directory with a variable in the Compose file' => $backup(7, ['ssh' => [['match' => 'config --format json', 'stdout' => json_encode(['services' => ['web' => ['volumes' => [['type' => 'bind', 'source' => '/srv/real', 'target' => '/data']]]]])], $size],
            'check' => fn (array $result) => expect($ssh($result))->toContain('/srv/real:/volume:ro')]),
        'fails for a file' => $backup(8, ['outcome' => 'failed', 'check' => $failed('not a directory')]),
        'fails without a volume' => $backup(9, ['outcome' => 'failed', 'check' => fn (array $result) => expect($queued($result))->toContain('BackupFailed')]),
        'uses the ID of the caller' => $backup(1, ['args' => $run(1, null, 'execution-of-the-caller')]),

        // Containers that stop during the backup.
        'stops the containers during the backup' => $backup(1, ['before' => $stops, 'ssh' => [$using, $size], 'check' => fn (array $result) => expect($ssh($result))->toContain('in aabbccddeeff 001122334455; do')]),
        'stops no container when none uses the volume' => $backup(1, ['before' => $stops, 'check' => fn (array $result) => expect($ssh($result))->not->toContain('docker stop')]),
        'starts the containers after a failed backup' => $backup(1, ['before' => $stops, 'ssh' => [$using, ['match' => 'docker stop', 'stderr' => 'No space left', 'exit_code' => 2], ['match' => 'cat ', 'stdout' => 'aabbccddeeff']], 'outcome' => 'failed',
            'check' => fn (array $result) => expect($execution($result))->toMatchArray(['stop_recovery_pending' => false, 'filename' => null, 'message' => 'No space left'])->and($ssh($result))->toContain('docker start')]),
        'plans a recovery when the containers do not start' => $backup(1, ['before' => $stops, 'ssh' => [$using, ['match' => 'docker stop', 'stderr' => 'No space left', 'exit_code' => 2], ['match' => 'status=0;', 'stderr' => 'Cannot start', 'exit_code' => 1]], 'outcome' => 'failed',
            'check' => fn (array $result) => expect($execution($result))->toMatchArray(['stop_recovery_pending' => true])->and($execution($result)['message'])->toContain('Container recovery failed: Cannot start')->and($queued($result))->toContain('VolumeBackupRecoveryJob')]),

        // Archives that fail.
        'removes the archive of a failed backup' => $backup(1, ['ssh' => [['match' => 'docker run', 'stderr' => 'tar: Cannot read', 'exit_code' => 2]], 'outcome' => 'failed', 'check' => fn (array $result) => expect($execution($result))->toMatchArray(['filename' => null, 'local_storage_deleted' => true])]),
        'keeps the name of an archive that it cannot remove' => $backup(2, ['ssh' => [['match' => 'docker run', 'stderr' => 'tar: Cannot read', 'exit_code' => 2], ['match' => 'rm -f', 'stderr' => 'Read-only file system', 'exit_code' => 1]], 'outcome' => 'failed',
            'check' => fn (array $result) => expect($execution($result)['filename'])->not->toBeNull()->and($execution($result)['message'])->toContain('Archive cleanup failed')]),
        'fails with an empty archive' => $backup(1, ['ssh' => [], 'outcome' => 'failed', 'check' => $failed('empty or was not created')]),
        'fails when the size cannot be read' => $backup(1, ['ssh' => [['match' => 'du -b', 'stderr' => 'gone', 'exit_code' => 1]], 'outcome' => 'failed', 'check' => $failed('gone')]),

        // Uploads.
        'uploads a backup' => $upload(more: ['check' => fn (array $result) => expect($execution($result))->toMatchArray(['s3_uploaded' => true, 'local_storage_deleted' => false, 's3_cleanup_pending' => false])]),
        'uploads a backup to two storages and removes the archive' => $upload(more: ['before' => $all($copies(1, 2), $set(1, ['disable_local_backup' => true])), 'check' => fn (array $result) => expect($execution($result))->toMatchArray(['s3_uploaded' => true, 'local_storage_deleted' => true])]),
        'uploads with curl when the endpoint has a path' => $upload(more: ['before' => $all($copies(3), $set(1, ['disable_local_backup' => true])), 'check' => fn (array $result) => expect($ssh($result))->toContain('curl --config')]),
        'keeps the archive that it cannot remove after the upload' => $upload([['match' => 'rm -f \'/data', 'stderr' => 'Read-only file system', 'exit_code' => 1]], ['before' => $all($copies(1, 2), $set(1, ['disable_local_backup' => true])), 'check' => $warned('the local archive could not be deleted')]),
        'keeps the archive when one of two uploads fails' => $upload([['match' => 's3-two', 'stderr' => 'Bad login s3-key-2', 'exit_code' => 1]], ['before' => $all($copies(1, 2), $set(1, ['disable_local_backup' => true])), 'check' => $warned('Storage 2: Bad login <REDACTED>')]),
        'plans the cleanup of an upload that fails' => $upload([['match' => 'mc cp', 'stderr' => 'reset', 'exit_code' => 124]], ['http' => [$bucket, $denied('AccessDenied')], 'check' => fn (array $result) => expect($execution($result))->toMatchArray(['status' => 'success', 's3_cleanup_pending' => true])->and($queued($result))->toContain('VolumeBackupRecoveryJob')]),
        'keeps the archive when the storage is gone' => $upload(more: ['before' => $all($copies(1), $gone(1), $set(1, ['disable_local_backup' => true])), 'check' => $warned('The selected backup storage no longer exists.')]),

        // Streams without a local archive.
        'streams a backup to one storage' => $stream(more: ['check' => fn (array $result) => expect($execution($result))->toMatchArray(['size' => 4096, 's3_uploaded' => true, 'local_storage_deleted' => true])->and($ssh($result))->not->toContain('mkdir')]),
        'streams a backup of a service with stopped containers' => $backup(2, ['before' => $all($set(2, ['save_s3' => true, 's3_storage_id' => 2, 'disable_local_backup' => true, 'stop_during_backup' => true])), 'ssh' => [$using, ['match' => 'mc pipe', 'stdout' => '4096']]]),
        'accepts a stream that fails after the object is complete' => $stream([['match' => 'mc pipe', 'exit_code' => 1], ['match' => 'archive.done', 'stdout' => '4096'], ['match' => 'mc stat', 'stdout' => '{"status":"success","type":"file","size":4096}']]),
        'fails when a stream stops early' => $stream([['match' => 'mc pipe', 'stderr' => 'Broken pipe', 'exit_code' => 1]], ['outcome' => 'failed', 'check' => fn (array $result) => expect($execution($result))->toMatchArray(['status' => 'failed', 'filename' => null, 's3_uploaded' => false, 's3_cleanup_pending' => false])]),
        'keeps the name of a partial stream' => $stream([['match' => 'mc pipe', 'stderr' => 'Broken pipe', 'exit_code' => 1]], ['outcome' => 'failed', 'http' => [$bucket, $denied('AccessDenied')], 'check' => fn (array $result) => expect($execution($result)['filename'])->not->toBeNull()->and($queued($result))->toContain('VolumeBackupRecoveryJob')]),
        'fails when the bucket is closed' => $stream(more: ['outcome' => 'failed', 'http' => [['match' => 'list-type=2', 'status' => 403, 'headers' => ['Content-Type' => 'application/xml'], 'body' => '<?xml version="1.0"?><Error><Code>AccessDenied</Code><Message>Access Denied.</Message></Error>']], 'check' => $failed('S3-only streaming backup failed')]),
        'fails when the login of a stream fails' => $stream([['match' => 'mc alias set', 'stderr' => 'Bad login s3-secret-1', 'exit_code' => 1]], ['outcome' => 'failed', 'check' => $failed('Bad login <REDACTED>')]),

        // Retention.
        'keeps an amount of local backups' => $backup(1, ['before' => $all($set(1, ['retention_amount_locally' => 2]), $history([1 => [], 2 => [], 3 => [], 4 => ['status' => 'failed', 'filename' => null]])), 'check' => fn (array $result) => expect($result['rows']['scheduled_volume_backup_executions']['removed'])->toBe([102, 103])]),
        'keeps days of local backups' => $backup(1, ['before' => $all($set(1, ['retention_days_locally' => 2]), $history([1 => [], 2 => [], 3 => []])), 'check' => fn (array $result) => expect($result['rows']['scheduled_volume_backup_executions']['removed'])->toBe([103])]),
        'keeps a size of local backups' => $backup(1, ['before' => $all($set(1, ['retention_max_storage_locally' => 1.5]), $history([1 => ['size' => 1 << 30], 2 => ['size' => 1 << 30], 3 => []])), 'check' => fn (array $result) => expect($result['rows']['scheduled_volume_backup_executions']['removed'])->toBe([102, 103])]),
        'keeps the records of archives that the server cannot delete' => $backup(1, ['before' => $all($set(1, ['retention_amount_locally' => 1]), $history([1 => [], 2 => ['local_storage_deleted' => true]])), 'ssh' => [['match' => 'day-1.tar.gz', 'stderr' => 'Read-only file system', 'exit_code' => 1], $size], 'check' => fn (array $result) => expect($result['rows']['scheduled_volume_backup_executions'])->not->toHaveKey('removed')]),
        'keeps the records that a recovery needs' => $backup(1, ['before' => $history([1 => ['local_storage_deleted' => true, 's3_cleanup_pending' => true], 2 => ['local_storage_deleted' => true, 'stop_recovery_pending' => true], 3 => ['local_storage_deleted' => true]]), 'check' => fn (array $result) => expect($result['rows']['scheduled_volume_backup_executions']['removed'])->toBe([103])]),
        'keeps an amount of copies in each storage' => $upload(more: ['before' => $all($copies(1, 2), $set(1, ['retention_amount_s3' => 2]), $history([1 => ['copies' => [1 => true, 2 => true]], 2 => ['copies' => [1 => true]], 3 => ['copies' => [1 => true, 2 => true], 'local_storage_deleted' => true]])), 'check' => fn (array $result) => expect($result['rows']['scheduled_volume_backup_executions']['removed'])->toBe([103])]),
        'keeps the record of a copy that the storage does not delete' => $upload(more: ['before' => $all($copies(1), $set(1, ['retention_amount_s3' => 1]), $history([1 => ['copies' => [1 => true], 'local_storage_deleted' => true]])), 'http' => [$bucket, $denied('AccessDenied')], 'check' => fn (array $result) => expect($result['rows']['scheduled_volume_backup_executions'])->not->toHaveKey('removed')]),
        'forgets the copies in a deleted storage' => $upload(more: ['before' => $all($copies(1), $set(1, ['retention_days_s3' => 1]), $history([1 => ['copies' => [2 => true], 'local_storage_deleted' => true], 2 => ['copies' => [2 => true]]]), $gone(2)), 'check' => null]),

        // Runs that do not start.
        'ends the occurrence of a scheduled backup' => $backup(1, ['args' => $run(1, 'occurrence-1'), 'before' => $occurrence(), 'check' => fn (array $result) => expect($result['rows']['scheduled_job_deliveries']['removed'])->toHaveCount(1)]),
        'ends the occurrence of a failed backup' => $backup(1, ['args' => $run(1, 'occurrence-1'), 'before' => $occurrence(), 'ssh' => [], 'outcome' => 'failed', 'check' => fn (array $result) => expect($result['rows']['scheduled_job_deliveries']['changed'][1]['status'])->toBe(['enqueued', 'failed'])]),
        'does not run an occurrence twice' => $backup(1, ['args' => $run(1, 'occurrence-1'), 'before' => $occurrence('failed'), 'check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        'skips the occurrence of a disabled schedule' => $backup(1, ['args' => $run(1, 'occurrence-1'), 'before' => $all($occurrence(), $set(1, ['enabled' => false])), 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])]),
        'skips a second run' => $backup(1, ['args' => $run(1, 'occurrence-1'), 'before' => $all($occurrence(), fn () => Cache::lock(VolumeBackupJob::lockKey(1), 600)->get()), 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])]),
        'tells the team that a backup works again' => $backup(1, ['before' => fn () => DB::table('notification_throttles')->insert(['notifiable_type' => ScheduledVolumeBackup::class, 'notifiable_id' => 1, 'notification' => BackupFailed::class, 'sent_at' => now()]), 'check' => fn (array $result) => expect($queued($result))->toContain('volume_backup_recovered')]),
        // The worker of Laravel would end the test process at the timeout.
        'recovers after a worker timeout' => $backup(1, ['runtimes' => ['go'], 'before' => $all($stops, $set(1, ['timeout' => 2])), 'ssh' => [$using, ['match' => 'docker stop', 'delay_ms' => 20000]], 'outcome' => 'failed',
            'check' => fn (array $result) => expect($execution($result))->toMatchArray(['status' => 'failed', 'filename' => null, 'local_storage_deleted' => true, 'stop_recovery_pending' => false])->and($ssh($result))->toContain('docker start')->and($queued($result))->toContain('BackupFailed')]),

        // Recovery.
        'removes a partial upload' => $recover(['check' => $recovery(['s3_cleanup_pending' => false])]),
        'keeps a complete upload' => $recover(['before' => $pending(replicas: [1 => null, 2 => true]), 'check' => fn (array $result) => expect($result['outside']['http'])->toHaveCount(1)]),
        'forgets a partial upload in a deleted storage' => $recover(['before' => $all($pending(), $gone(1)), 'check' => null]),
        'ends a cleanup without a file name' => $recover(['before' => $pending(['filename' => null]), 'check' => $recovery(['s3_cleanup_pending' => false])]),
        'reports a storage that rejects the login' => $recover(['http' => [$denied('SignatureDoesNotMatch')], 'check' => $recovery(['recovery_error' => 's3_auth', 'recovery_needs_attention' => true])]),
        'reports a bucket that is gone' => $recover(['http' => [$denied('NoSuchBucket')], 'check' => $recovery(['recovery_error' => 's3_bucket'])]),
        'reports another error of the storage' => $recover(['http' => [$denied('Teapot')], 'check' => $recovery(['recovery_error' => 'unknown'])]),
        'starts the containers' => $recover(['before' => $pending($stopped), 'ssh' => [['match' => 'cat ', 'stdout' => "aabbccddeeff\nbad\n"]], 'check' => $recovery(['stop_recovery_pending' => false])]),
        'reports containers that do not start' => $recover(['before' => $pending(['stop_recovery_pending' => true]), 'ssh' => [['match' => 'status=0', 'stderr' => 'Cannot start', 'exit_code' => 1]], 'check' => $recovery(['recovery_error' => 'remote_command', 'recovery_needs_attention' => true, 's3_cleanup_pending' => false])]),
        'waits for a server that does not answer' => $recover(['before' => $pending($stopped), 'ssh' => [['match' => 'cat ', 'stderr' => 'ssh: connect to host 192.0.2.10 port 22: Connection refused', 'exit_code' => 1]], 'check' => $recovery(['recovery_error' => 'server_unreachable'])]),
        'ends a recovery without a volume' => $recover(['before' => $all($pending($stopped), fn () => DB::table('local_persistent_volumes')->where('id', 11)->delete()), 'check' => $recovery(['stop_recovery_pending' => false])]),
        'waits for a user after a failed recovery' => $recover(['before' => $pending(['recovery_needs_attention' => true]), 'check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        'does nothing without a pending recovery' => $recover(['before' => $pending(['s3_cleanup_pending' => false]), 'check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        'does not recover during a backup' => $recover(['before' => $all($pending(), fn () => Cache::lock(VolumeBackupJob::lockKey(1), 600)->get()), 'check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        'recovers once at a time' => $recover(['before' => $all($pending(), fn () => Cache::lock('laravel_unique_job:'.VolumeBackupRecoveryJob::class.':101', 600)->get()), 'outcome' => 'dropped', 'check' => null]),

        'deletes a schedule with its archives and their copies' => $delete($history([1 => ['copies' => [1 => true]], 2 => ['local_storage_deleted' => true, 'copies' => [2 => true]], 3 => []]), ['http' => [$deleted],
            'check' => fn (array $result) => expect($ssh($result))->toContain('day-1.tar.gz', 'day-3.tar.gz')->and($result['outside']['http'])->toHaveCount(2)
                ->and($result['rows']['scheduled_volume_backups'])->toHaveKey('removed')]),
        'deletes a schedule whose volume is gone' => $delete($all($history([1 => ['local_storage_deleted' => true, 'copies' => [1 => true]]]), $noVolume), ['http' => [$deleted]]),
        'keeps a schedule whose copy cannot be deleted' => $delete($all($history([1 => ['copies' => [1 => true]], 2 => ['copies' => [2 => true]]])), ['http' => [$denied('AccessDenied')]]),
        'keeps a schedule whose archives are on an unknown server' => $delete($all($history([1 => []]), $noVolume)),
        'keeps a schedule while its backup runs' => $delete($history([1 => ['status' => 'running']])),
    ],
];
