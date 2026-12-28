<?php

use App\Models\DatabaseBackupS3Replica;
use App\Models\EnvironmentVariable;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\SecretManagerLink;
use Tests\Support\LaravelGoStubs\Vault;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

return [
    'fixtures' => function (object $f): void {
        foreach (array_diff(Fixtures::databaseKinds(), ['postgresql']) as $kind) {
            $f->$kind = Fixtures::database($f, $kind);
        }
        $f->server->update(['private_key_id' => PrivateKey::factory()->create(['uuid' => 'store-key', 'team_id' => $f->team->id])->id]);
        $s3 = fn (int $team, string $uuid) => S3Storage::forceCreate(['uuid' => $uuid, 'name' => $uuid, 'region' => 'eu-central-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'bucket', 'endpoint' => "http://$uuid.example.com", 'team_id' => $team, 'is_usable' => true]);
        [$f->a, $f->b, $f->c] = [$s3($f->team->id, 'store-a'), $s3($f->team->id, 'store-b'), $s3($f->team->id, 'store-c')];
        $s3($f->other->team->id, 'other-s3');
        $backup = fn (string $uuid, object $database, int $team, array $more = []) => ScheduledDatabaseBackup::forceCreate($more + ['uuid' => $uuid, 'created_at' => '2026-01-01 00:00:0'.ScheduledDatabaseBackup::count(), 'team_id' => $team, 'frequency' => 'daily', 'save_s3' => false, 'database_id' => $database->id, 'database_type' => $database->getMorphClass()]);
        $f->plain = $backup('store-plain', $f->database, $f->team->id);
        $f->stored = $backup('store-stored', $f->database, $f->team->id, ['save_s3' => true, 's3_storage_id' => $f->b->id]);
        $f->stored->s3Storages()->sync([$f->a->id, $f->b->id]);
        $f->column = $backup('store-column', $f->database, $f->team->id, ['s3_storage_id' => $f->a->id]);
        $backup('store-elsewhere', $f->mysql, $f->team->id);
        $backup('other-backup', $f->other->database, $f->other->team->id);
        $record = function (object $backup, string $uuid, array $more = [], array $copies = []): void {
            $execution = ScheduledDatabaseBackupExecution::forceCreate($more + ['uuid' => $uuid, 'created_at' => '2026-02-01 00:00:0'.substr($uuid, -1), 'scheduled_database_backup_id' => $backup->id, 'status' => 'success', 'filename' => "/data/coolify/backups/it's/$uuid/dump.gz", 's3_uploaded' => $copies === [] ? null : true]);
            foreach ($copies as $storage => $copy) {
                DatabaseBackupS3Replica::forceCreate($copy + ['execution_id' => $execution->id, 's3_storage_id' => $storage ?: null, 's3_uploaded' => true]);
            }
        };
        $record($f->plain, 'store-e1', copies: [$f->a->id => [], $f->b->id => [], $f->c->id => ['s3_uploaded' => false]]);
        $record($f->plain, 'store-e2', ['local_storage_deleted' => true]);
        $record($f->plain, 'store-e3', ['filename' => null], [$f->a->id => []]);
        $record($f->plain, 'store-e4', copies: [$f->a->id => [], $f->b->id => []]);
        $record($f->plain, 'store-e5', copies: [$f->a->id => [], 0 => []]);
        $record($f->plain, 'store-e6');
        $record($f->stored, 'store-e7', copies: [$f->a->id => [], $f->b->id => ['s3_storage_deleted' => true]]);
        $record($f->stored, 'store-e8');
        $record($f->column, 'store-e9');
        $files = S3Storage::forceCreate(['uuid' => 'store-files', 'name' => 'files', 'type' => 'sftp', 'region' => 'eu', 'key' => 'login', 'secret' => 'files secret', 'endpoint' => 'sftp://files.example.com/x', 'team_id' => $f->team->id, 'is_usable' => true,
            'sftp_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f']);
        $dav = S3Storage::forceCreate(['uuid' => 'store-dav', 'name' => 'dav', 'type' => 'webdav', 'region' => 'eu', 'key' => 'login', 'secret' => 'files secret', 'endpoint' => 'http://dav.example.com', 'team_id' => $f->team->id, 'is_usable' => true]);
        $f->files = $backup('store-remote', $f->database, $f->team->id, ['save_s3' => true, 's3_storage_id' => $files->id]);
        foreach (['store-r1', 'store-r2', 'store-r3'] as $uuid) {
            $record($f->files, $uuid, ['local_storage_deleted' => true, 'message' => $uuid === 'store-r2' ? 'failed with remote-secret-one {{vault.TOKEN}}' : null], [$files->id => [], $dav->id => []]);
        }
    },
    'run' => function (object $f, Calls $call): void {
        $url = "/api/v1/databases/{$f->database->uuid}/backups";
        $valid = ['frequency' => 'daily'];

        // Messages without the values of a secret manager
        Vault::link($f->database, $f->team->id);
        Vault::variables($f->database, ['REMOTE' => '{{vault.TOKEN}}', 'OPS' => '{{vault.ops.TOKEN}}']);
        $call->mayLog('cannot read the remote secrets');
        foreach ([Vault::replies(), Vault::refusal()] as $http) {
            $call->outside([], $http);
            $call('GET', "$url/store-remote/executions");
            $call('GET', $url);
            $call('GET', '/api/v1/databases');
        }
        $call->outside();
        $call->mayLog();
        SecretManagerLink::query()->delete();
        EnvironmentVariable::query()->whereIn('key', ['REMOTE', 'OPS'])->delete();

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404, 'scopedResource' => 404] as $role => $status) {
            $call('POST', $url, $valid, $status, $role);
            $call('PATCH', "$url/store-plain", $valid, $status, $role);
            $call('DELETE', "$url/store-plain", null, $status, $role);
            $call('DELETE', "$url/store-plain/executions/store-e1", null, $status, $role);
        }
        $other = "/api/v1/databases/{$f->other->database->uuid}/backups";
        $call('POST', $other, $valid, 404);
        $call('PATCH', "$other/other-backup", $valid, 404);
        $call('DELETE', "$other/other-backup", null, 404);
        foreach (['other-backup', 'store-elsewhere', 'missing'] as $uuid) {
            $call('PATCH', "$url/$uuid", $valid, 404);
            $call('DELETE', "$url/$uuid", null, 404);
            $call('DELETE', "$url/$uuid/executions/store-e1", null, 404);
        }
        $call('DELETE', "$url/store-plain/executions/store-e7", null, 404);
        $call('POST', $url, null, 400);
        $call('PATCH', "$url/store-plain", null, 400);
        $call('POST', $url, ['backup_now' => true] + $valid, 403, 'write');
        $call('PATCH', "$url/store-plain", ['backup_now' => true], 403, 'write');
        $call('POST', $url, ['s3_storage_uuid' => 'store-a'] + $valid, 403, 'granted');
        $call('PATCH', "$url/store-plain", ['s3_storage_uuid' => 'store-a'], 403, 'granted');
        $call('PATCH', "$url/store-column", ['s3_storage_uuid' => 'store-a', 'save_s3' => true], 403, 'granted');
        $call('PATCH', "$url/store-stored", ['s3_storage_uuids' => ['store-a', 'store-b', 'store-c']], 403, 'granted');
        $call('POST', $url, $valid, 201, 'granted');
        $call('PATCH', "$url/store-stored", ['s3_storage_uuids' => ['store-a', 'store-b'], 'save_s3' => true], 200, 'granted');

        // Validation
        $numbers = ['database_backup_retention_amount_locally', 'database_backup_retention_days_locally', 'database_backup_retention_max_storage_locally', 'database_backup_retention_amount_s3', 'database_backup_retention_days_s3', 'database_backup_retention_max_storage_s3', 'timeout', 'missing_backup_notification_days'];
        foreach ([
            ['frequency' => 5], ['frequency' => 'sometimes'], ['frequency' => '61 * * * *'], array_fill_keys($numbers, -1), array_fill_keys($numbers, 'x'), ['timeout' => 36001, 'missing_backup_notification_days' => 366],
            ['enabled' => 'x', 'save_s3' => 'x', 'disable_local_backup' => 'x', 'dump_all' => 'x', 'backup_now' => 'x', 'databases_to_backup' => 5],
            ['s3_storage_uuid' => 'missing'], ['s3_storage_uuid' => 5], ['s3_storage_uuid' => 'other-s3'], ['s3_storage_uuids' => 'store-a'], ['s3_storage_uuids' => ['store-a', 'store-a', 5]],
            ['s3_storage_uuids' => ['store-a', 'other-s3']], ['s3_storage_uuids' => ['store-a'], 's3_storage_uuid' => 'store-b'], ['s3_storage_uuids' => [], 's3_storage_uuid' => 'store-b'],
            ['save_s3' => true, 's3_storage_uuids' => []], ['save_s3' => true], ['disable_local_backup' => true], ['x' => 1, 'type' => 'y', 'uuid' => $f->database->uuid],
            ['databases_to_backup' => 'a;b'], ['databases_to_backup' => 'a,b$(id)'], ['databases_to_backup' => 'db:one,two&'], ['databases_to_backup' => 'd`b:one'], ['databases_to_backup' => "a\tb"],
        ] as $body) {
            $call('POST', $url, $body + $valid, 422);
            $call('PATCH', "$url/store-plain", $body, 422);
        }
        $call('POST', $url, ['enabled' => true], 422);
        $call('POST', $url, ['frequency' => ''], 422);

        // Create
        $all = [
            'enabled' => false, 'dump_all' => true, 'frequency' => '*/5 * * * 1-5', 'databases_to_backup' => 'one, two', 'timeout' => 60, 'missing_backup_notification_days' => 3,
            'database_backup_retention_amount_locally' => 1, 'database_backup_retention_days_locally' => 2, 'database_backup_retention_max_storage_locally' => 1.5,
            'database_backup_retention_amount_s3' => '4', 'database_backup_retention_days_s3' => 5, 'database_backup_retention_max_storage_s3' => 6,
        ];
        foreach (Fixtures::databaseKinds() as $kind) {
            $database = $kind === 'postgresql' ? $f->database : $f->$kind;
            $status = in_array($kind, ['redis', 'keydb', 'dragonfly'], true) ? 422 : 201;
            $call('POST', "/api/v1/databases/$database->uuid/backups", $valid, $status, 'write');
            $call('POST', "/api/v1/databases/$database->uuid/backups", ['backup_now' => true, 'databases_to_backup' => '', 'enabled' => false] + $valid, $status);
        }
        $call('POST', $url, $all, 201);
        $call('POST', $url, ['save_s3' => true, 'disable_local_backup' => true, 's3_storage_uuid' => 'store-b'] + $all, 201);
        $call('POST', $url, ['s3_storage_uuids' => ['store-c', 'store-a'], 's3_storage_uuid' => 'store-a'] + $valid, 201);
        $call('POST', $url, ['s3_storage_uuids' => ['store-c', 'store-a'], 'save_s3' => true] + $valid, 201);
        $call('POST', $url, ['s3_storage_uuids' => []] + $valid, 201);
        $call('POST', "/api/v1/databases/{$f->mongodb->uuid}/backups", ['databases_to_backup' => 'one:a, b|two| all|*'] + $valid, 201);

        // Update
        foreach ([
            $valid, $all, $all, ['name' => 'x', 'is_static' => true], ['frequency' => ''], ['enabled' => true, 'backup_now' => true], ['databases_to_backup' => null], ['s3_storage_uuid' => null], ['s3_storage_uuid' => 'store-b'],
            ['s3_storage_uuids' => ['store-c', 'store-b'], 'save_s3' => true, 'disable_local_backup' => true], ['s3_storage_uuid' => 'store-b'], ['s3_storage_uuid' => 'store-a'], ['save_s3' => false], ['s3_storage_uuids' => []],
        ] as $body) {
            $call('PATCH', "$url/store-plain", $body, isset($body['name']) || ($body['frequency'] ?? null) === '' ? 422 : 200);
        }
        $call('PATCH', "$url/store-stored", ['s3_storage_uuid' => 'store-a']);
        $call('PATCH', "$url/store-stored", ['s3_storage_uuids' => []], 422);
        $call('PATCH', "$url/store-column", ['s3_storage_uuid' => 'store-a'], 200, 'granted');

        // Delete executions
        $execution = fn (string $uuid): string => "$url/store-plain/executions/$uuid";
        $call->outside(ssh: [['match' => 'rm -f', 'exit_code' => 1, 'stderr' => 'Read-only file system']]);
        $call('DELETE', $execution('store-e6').'?delete_s3=1', null, 500);
        $call->outside(ssh: [['match' => '[ -d', 'sequence' => [['stdout' => 'empty'], ['stdout' => 'not empty']]]]);
        $call('DELETE', $execution('store-e6'), null, 200, 'granted');
        $call->outside(http: [['match' => 'store-b.example.com', 'status' => 403, 'body' => '<Error><Code>AccessDenied</Code></Error>'], ['match' => 'store-a.example.com', 'status' => 200]]);
        $call('DELETE', $execution('store-e4').'?delete_s3=true', null, 500);
        $call('DELETE', $execution('store-e5'), ['delete_s3' => true], 500);
        $call->outside(http: [['match' => '.example.com', 'status' => 200]]);
        $call('DELETE', $execution('store-e1'), ['delete_s3' => true]);
        $call('DELETE', $execution('store-e1'), null, 404);
        $call('DELETE', $execution('store-e2'));
        $call('DELETE', $execution('store-e3').'?delete_s3=1');

        // Delete copies on SFTP and WebDAV
        $name = fn (string $uuid): string => "/x/data/coolify/backups/it's/$uuid/dump.gz";
        $sftp = ['match' => 'sftp ', 'sizes' => [$name('store-r1') => 5, $name('store-r2') => 5]];
        $entry = ['match' => 'PROPFIND ', 'status' => 207, 'headers' => ['Content-Type' => 'application/xml'], 'body' => '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/x</d:href><d:propstat><d:prop><d:resourcetype/></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>'];
        $call->outside([['refuse' => ['remove '.$name('store-r1') => [3, 'Permission denied']]] + $sftp], [$entry]);
        $call('DELETE', "$url/store-remote/executions/store-r1?delete_s3=1", null, 500);
        $call->outside([$sftp], [$entry, ['match' => 'DELETE ', 'status' => 423]]);
        $call('DELETE', "$url/store-remote/executions/store-r1?delete_s3=1", null, 500);
        $call->outside([$sftp], [$entry, ['match' => 'DELETE ', 'status' => 204]]);
        $call('DELETE', "$url/store-remote/executions/store-r1?delete_s3=1");
        $call('DELETE', "$url/store-remote?delete_s3=1");

        // Delete schedules. An intended difference: Go deletes the files of all backups with one command.
        $call->differs('ssh');
        $call('DELETE', "$url/store-plain?delete_s3=1", null, 500);
        $call->differs('ssh');
        $call('DELETE', "$url/store-plain");
        $f->server->update(['user' => 'ubuntu']);
        $call->differs('ssh');
        $call('DELETE', "$url/store-stored", ['delete_s3' => true]);
        $f->server->settings()->update(['is_reachable' => false]);
        $call('DELETE', "$url/store-column", null, 200, 'granted');
    },
];
