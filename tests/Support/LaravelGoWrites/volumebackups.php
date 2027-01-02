<?php

use App\Jobs\VolumeBackupJob;
use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Server;
use App\Models\ServiceApplication;
use App\Models\VolumeBackupS3Replica;
use Illuminate\Support\Facades\Cache;
use Tests\Support\LaravelGoWrites\Support\Calls;

$types = ['applications' => 'application', 'databases' => 'database', 'services' => 'service'];

return [
    'fixtures' => function (object $f) use ($types): void {
        $storages = [];
        foreach (['one', 'two', 'three'] as $name) {
            $storages[$name] = S3Storage::withoutEvents(fn () => S3Storage::forceCreate(['uuid' => "store-s3-$name", 'name' => $name, 'region' => 'eu-central-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => "bucket-$name", 'endpoint' => 'http://s3.example.com', 'team_id' => $f->team->id, 'is_usable' => $name !== 'three']));
        }
        foreach (['sftp' => ['endpoint' => 'sftp://files.example.com/x', 'sftp_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f'], 'webdav' => ['endpoint' => 'http://dav.example.com']] as $name => $more) {
            $storages[$name] = S3Storage::withoutEvents(fn () => S3Storage::forceCreate($more + ['uuid' => "store-$name", 'name' => $name, 'type' => $name, 'region' => 'eu', 'key' => 'login', 'secret' => 'files secret', 'team_id' => $f->team->id, 'is_usable' => true]));
        }
        S3Storage::withoutEvents(fn () => S3Storage::forceCreate(['uuid' => 'other-s3', 'name' => 'other', 'region' => 'eu', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'other', 'endpoint' => 'http://s3.example.com', 'team_id' => $f->other->team->id, 'is_usable' => true]));

        $f->web = ServiceApplication::create(['service_id' => $f->service->id, 'name' => 'web', 'image' => 'nginx']);
        $sudo = Server::factory()->create(['uuid' => 'store-sudo', 'team_id' => $f->team->id, 'name' => 'sudo', 'ip' => '10.0.0.3', 'user' => 'ubuntu']);
        $sudo->settings->update(['is_reachable' => true, 'is_usable' => true]);
        Server::query()->where('team_id', $f->team->id)->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $f->team->id])->id]);
        $f->rootless = Application::factory()->create(['uuid' => 'store-rootless', 'destination_id' => $sudo->standaloneDockers()->firstOrFail()->id] + $f->location);

        $backups = [
            'local' => [['filename' => '/data/coolify/backups/volumes/x/a.tar.gz'], ['filename' => "/data/coolify/backups/volumes/x/it's.tar.gz", 'status' => 'failed'], ['filename' => '/data/coolify/backups/volumes/y/b.tar.gz'], ['filename' => null], ['filename' => '/gone', 'local_storage_deleted' => true]],
            's3' => [['filename' => '/data/a b.tar.gz', 'local_storage_deleted' => true, 's3' => ['one' => [true, false], 'two' => [true, false]]], ['filename' => '/data/c.tar.gz', 'local_storage_deleted' => true, 's3' => ['one' => [true, true], 'two' => [false, false]]]],
            'files' => [['filename' => '/data/f.tar.gz', 'local_storage_deleted' => true, 's3' => ['sftp' => [true, false], 'webdav' => [true, false]]]],
            'running' => [['status' => 'running']],
            'recovery' => [['stop_recovery_pending' => true]],
            'cleanup' => [['s3_cleanup_pending' => true]],
            'locked' => [],
            'empty' => [],
        ];
        foreach ($types + ['rootless' => 'rootless'] as $type => $kind) {
            $owner = $kind === 'service' ? $f->web : $f->{$kind};
            foreach (['new', 'new-two', ...array_keys($backups)] as $minutes => $name) {
                $volume = (new LocalPersistentVolume)->forceFill(['uuid' => "store-$kind-$name", 'name' => "store-$kind-$name", 'mount_path' => "/$name", 'resource_id' => $owner->id, 'resource_type' => $owner->getMorphClass()]);
                $volume->saveQuietly();
                if (! isset($backups[$name])) {
                    continue;
                }
                $backup = ScheduledVolumeBackup::forceCreate(['uuid' => "store-backup-$kind-$name", 'backupable_type' => LocalPersistentVolume::class, 'backupable_id' => $volume->id, 'team_id' => $f->team->id, 'frequency' => 'daily', 'timeout' => 3600]);
                foreach ($backups[$name] as $i => $execution) {
                    $copies = $execution['s3'] ?? [];
                    unset($execution['s3']);
                    $row = ScheduledVolumeBackupExecution::forceCreate($execution + ['uuid' => "store-execution-$kind-$name-$i", 'status' => 'success', 'scheduled_volume_backup_id' => $backup->id, 's3_uploaded' => $copies !== [], 'created_at' => now()->subMinutes($minutes * 10 + $i)]);
                    foreach ($copies as $storage => [$uploaded, $deleted]) {
                        VolumeBackupS3Replica::forceCreate(['execution_id' => $row->id, 's3_storage_id' => $storages[$storage]->id, 's3_uploaded' => $uploaded, 's3_storage_deleted' => $deleted]);
                    }
                }
            }
            foreach (['folder' => ['is_directory' => true], 'file' => ['is_directory' => false]] as $name => $more) {
                (new LocalFileVolume)->forceFill($more + ['uuid' => "store-$kind-$name", 'fs_path' => "./$name", 'mount_path' => "/$name", 'resource_id' => $owner->id, 'resource_type' => $owner->getMorphClass()])->saveQuietly();
            }
        }
        (new LocalPersistentVolume)->forceFill(['uuid' => 'other-volume', 'name' => 'other', 'mount_path' => '/x', 'resource_id' => $f->other->application->id, 'resource_type' => Application::class])->saveQuietly();
    },
    'run' => function (object $f, Calls $call) use ($types): void {
        $daily = ['frequency' => 'daily'];
        $empty = ['match' => 'ls -A', 'sequence' => [['stdout' => 'empty'], ['stdout' => 'empty'], ['stdout' => 'not empty']]];
        foreach ($types as $type => $kind) {
            $url = fn (string $storage): string => "/api/v1/$type/store-$kind/storages/store-$kind-$storage/backups";

            foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                $call('PUT', $url('new'), $daily, $status, $role);
                $call('DELETE', $url('empty'), null, $status, $role);
                $call('POST', $url('empty').'/run', null, $status, $role);
            }
            $call('PUT', $url('new'), $daily, 403, 'deploy');
            $call('DELETE', $url('empty'), null, 403, 'write');
            $call('POST', $url('empty').'/run', null, 403, 'write');

            // Validation
            foreach ([
                ['frequency' => null], ['frequency' => 5], ['frequency' => str_repeat('x', 256)], ['frequency' => 'sometimes'], ['enabled' => 'x'], ['enabled' => null], ['save_s3' => 5], ['disable_local_backup' => true], ['disable_local_backup' => 'yes'], ['stop_during_backup' => null],
                ['save_s3' => true], ['save_s3' => true, 's3_storage_uuid' => 5], ['save_s3' => true, 's3_storage_uuid' => 'missing'], ['save_s3' => true, 's3_storage_uuid' => 'other-s3'], ['save_s3' => true, 's3_storage_uuid' => 'store-s3-three'],
                ['s3_storage_uuids' => 'x'], ['save_s3' => true, 's3_storage_uuids' => 'x'], ['save_s3' => true, 's3_storage_uuids' => []], ['save_s3' => true, 's3_storage_uuids' => null], ['save_s3' => true, 's3_storage_uuids' => ['store-s3-one', 'store-s3-one']], ['save_s3' => true, 's3_storage_uuids' => ['store-s3-one', 5]],
                ['save_s3' => true, 's3_storage_uuids' => ['store-s3-one', 'other-s3']], ['save_s3' => true, 's3_storage_uuid' => 'store-s3-two', 's3_storage_uuids' => ['store-s3-one']],
                ['retention_amount_locally' => -1], ['retention_amount_locally' => 10001], ['retention_days_locally' => 'x'], ['retention_days_locally' => 2147483648], ['retention_max_storage_locally' => 'x'], ['retention_max_storage_locally' => 10000000000], ['retention_max_storage_locally' => -0.5],
                ['retention_amount_s3' => 1.5], ['retention_days_s3' => null], ['retention_max_storage_s3' => []], ['timeout' => 59], ['timeout' => 36001], ['missing_backup_notification_days' => 366], ['uuid' => 'x', 'storage_uuid' => 'y'],
            ] as $body) {
                $call('PUT', $url('new'), $body + $daily, 422);
            }
            $call('PUT', $url('new'), [], 400);
            $call('PUT', $url('new'), '{"frequency":', 400);
            $call('PUT', $url('file'), $daily, 422);
            $call('PUT', $url('missing'), $daily, 404);
            $call('PUT', "/api/v1/$type/store-$kind/storages/other-volume/backups", $daily, 404);
            $call('PUT', "/api/v1/$type/missing/storages/x/backups", $daily, 404);
            $call('DELETE', "/api/v1/$type/missing/storages/x/backups", null, 404);
            $call('POST', "/api/v1/$type/missing/storages/x/backups/run", null, 404);

            // Changes
            $s3 = ['save_s3' => true, 's3_storage_uuids' => ['store-s3-one', 'store-s3-two']];
            $call('PUT', $url('new'), $daily, 201, 'write');
            $call('PUT', $url('new'), ['stop_during_backup' => true] + $daily, 403, 'write');
            $call('PUT', $url('new'), ['stop_during_backup' => true, 'enabled' => false, 'timeout' => '60', 'missing_backup_notification_days' => 0, 'retention_amount_locally' => 0, 'retention_max_storage_locally' => '1.25', 'retention_days_s3' => 3] + $daily, 200, 'scoped');
            $call('PUT', $url('new'), $s3 + $daily, 403, 'scoped');
            $call('PUT', $url('new'), $s3 + $daily, 403, 'granted');
            $call('PUT', $url('new'), $s3 + ['s3_storage_uuid' => 'store-s3-two', 'disable_local_backup' => 1] + $daily, 200, 'write');
            $call('PUT', $url('new'), $s3 + ['frequency' => '*/5 * * * *'], 200, 'scoped');
            $call('PUT', $url('new'), ['save_s3' => true, 's3_storage_uuid' => 'store-s3-one'] + $daily, 200, 'granted');
            $call('PUT', $url('new'), ['s3_storage_uuids' => ['store-s3-two']] + $daily);
            $call('PUT', $url('new'), $daily);
            $call('PUT', $url('new'), $daily);
            $call('PUT', $url('new-two'), $s3 + $daily, 403, 'scoped');
            $call('PUT', $url('new-two'), $s3 + $daily, 201);
            $call('PUT', $url('folder'), $daily, 201, 'granted');

            // Runs
            $call->random(['execution_uuid', 'executionUuid']);
            $call('POST', $url('new').'/run', null, 403, 'deploy');
            $call('POST', $url('new').'/run', null, 200, 'granted');
            $call('POST', $url('folder').'/run', null, 200, 'scoped');
            $call('POST', $url('file').'/run', null, 404);
            $call('POST', $url('missing').'/run', null, 404);

            // Deletions
            foreach (['running', 'recovery', 'cleanup'] as $name) {
                $call('DELETE', $url($name), null, 409);
            }
            $id = ScheduledVolumeBackup::query()->where('uuid', "store-backup-$kind-locked")->value('id');
            $lock = Cache::lock(VolumeBackupJob::lockKey($id), 60);
            $lock->get();
            $call('DELETE', $url('locked'), null, 409);
            $lock->release();
            $call('DELETE', $url('locked'), null, 200, 'granted');
            $call('DELETE', $url('file'), null, 404);
            $call('DELETE', $url('missing'), null, 404);
            $call('DELETE', $url('new'), null, 200, 'scoped');
            $call->outside(ssh: [['match' => 'rm -f', 'exit_code' => 1, 'stderr' => 'Read-only file system']]);
            $call('DELETE', $url('local'), null, 409);
            $call->outside(ssh: [$empty]);
            $call('DELETE', $url('local'));
            $call->outside(http: [['match' => 'bucket-one', 'status' => 204], ['match' => 'bucket-two', 'status' => 403]]);
            $call('DELETE', $url('s3'), null, 409);
            $call->outside(http: [['match' => 'DELETE', 'status' => 204]]);
            $call('DELETE', $url('s3'));
            $sftp = ['match' => 'sftp ', 'sizes' => ['/x/data/f.tar.gz' => 5]];
            $entry = ['match' => 'PROPFIND ', 'status' => 207, 'headers' => ['Content-Type' => 'application/xml'], 'body' => '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/x</d:href><d:propstat><d:prop><d:resourcetype/></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>'];
            $call->outside([['refuse' => ['remove /x/data/f.tar.gz' => [3, 'Permission denied']]] + $sftp], [$entry]);
            $call('DELETE', $url('files'), null, 409);
            $call->outside([$sftp], [$entry, ['match' => 'DELETE ', 'status' => 423]]);
            $call('DELETE', $url('files'), null, 409);
            $call->outside([$sftp], [$entry, ['match' => 'DELETE ', 'status' => 204]]);
            $call('DELETE', $url('files'));
            $call->outside();
        }
        $call->outside(ssh: [$empty]);
        $call('DELETE', '/api/v1/applications/store-rootless/storages/store-rootless-local/backups');
    },
];
