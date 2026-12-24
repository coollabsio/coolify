<?php

use App\Jobs\CleanupInstanceStuffsJob;
use App\Jobs\DatabaseBackupJob;
use App\Jobs\DeleteFileDownloadJob;
use App\Jobs\DeleteResourceJob;
use App\Jobs\VolumeBackupJob;
use App\Jobs\VolumeBackupRecoveryJob;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledVolumeBackupExecution;
use Illuminate\Support\Facades\DB;
use phpseclib3\Crypt\EC;
use Tests\Support\LaravelGoStubs\FtpsServer;
use Tests\Support\LaravelGoStubs\Rclone;

/*
 * Backups on SFTP, FTPS and WebDAV storages. The storages are 11 (SFTP with a password), 12 (FTPS), 13 (WebDAV),
 * 14 (SFTP with a private key) and 15 (SFTP without a saved host key).
 */

$databases = (require __DIR__.'/backups_database.php')['seed'];
$volumes = (require __DIR__.'/backups_volume.php')['seed'];
$storages = function (): void {
    $hostKey = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f';
    $key = PrivateKey::factory()->create(['team_id' => 0, 'is_git_related' => false, 'private_key' => EC::createKey('Ed25519')->toString('OpenSSH')]);
    foreach ([
        11 => ['type' => 'sftp', 'endpoint' => 'sftp://files.example.com:2222/backups/db', 'sftp_host_key' => $hostKey],
        12 => ['type' => 'ftps', 'endpoint' => 'ftps://localhost:21/backups/a%20b'],
        13 => ['type' => 'webdav', 'endpoint' => 'http://dav.example.com/files/a%20b/'],
        14 => ['type' => 'sftp', 'endpoint' => 'sftp://files.example.com', 'sftp_host_key' => $hostKey, 'private_key_id' => $key->id, 'secret' => ''],
        15 => ['type' => 'sftp', 'endpoint' => 'sftp://files.example.com/x'],
    ] as $id => $values) {
        S3Storage::forceCreate(['id' => $id, 'uuid' => "files-$id", 'name' => "Files $id", 'region' => 'eu', 'key' => 'login', 'secret' => "files secret/+$id", 'bucket' => null, 'team_id' => 0, 'is_usable' => true, ...$values]);
    }
    InstanceSettings::find(0)->update(['webhook_allow_localhost' => true, 'webhook_allowed_internal_hosts' => ['localhost']]);
};
$volumeSeed = function () use ($volumes, $storages): void {
    $volumes();
    $storages();
};

$all = fn (Closure ...$steps): Closure => function () use ($steps) {
    array_walk($steps, fn (Closure $step) => $step());
};
$set = fn (string $table, array $values): Closure => fn () => DB::table($table)->where('id', 1)->update($values);
$copies = fn (string $kind, int ...$storages): Closure => function () use ($kind, $storages) {
    DB::table("scheduled_{$kind}_backups")->where('id', 1)->update(['save_s3' => true, 's3_storage_id' => $storages[0]]);
    DB::table("scheduled_{$kind}_backup_s3_storage")->insert(array_map(fn (int $id): array => ["scheduled_{$kind}_backup_id" => 1, 's3_storage_id' => $id], $storages));
};
$ftps = fn (array $rules = []): Closure => fn () => DB::table('s3_storages')->where('id', 12)->update(['endpoint' => 'ftps://localhost:'.FtpsServer::start($rules + ['directories' => ['/backups', '/backups/a b']]).'/backups/a%20b']);
// Older backups of schedule 1, one for each day before the test time, with copies on the storages.
$history = fn (string $kind, int $days, array $storages, array $values = [], array $copy = []): Closure => function () use ($kind, $days, $storages, $values, $copy) {
    [$class, $end] = $kind === 'database' ? [ScheduledDatabaseBackupExecution::class, 'dmp'] : [ScheduledVolumeBackupExecution::class, 'tar.gz'];
    foreach (range(1, $days) as $day) {
        $id = 100 + $day;
        $class::forceCreate(['id' => $id, 'uuid' => "execution-$day", "scheduled_{$kind}_backup_id" => 1, 'status' => 'success', 'size' => 1024, 'filename' => "/data/coolify/backups/old/day $day/one.$end", 'local_storage_deleted' => true,
            'created_at' => now()->subDays($day), ...($kind === 'database' ? ['database_name' => 'shop'] : []), ...$values]);
        foreach ($storages as $storage) {
            DB::table("{$kind}_backup_s3_replicas")->insert(['execution_id' => $id, 's3_storage_id' => $storage, 's3_uploaded' => true, 's3_storage_deleted' => false, 'created_at' => now()->subDays($day), ...$copy]);
        }
    }
};

$plain = function (array $result): array {
    foreach ($result['outside']['http'] as &$request) {
        $request['headers'] = array_diff_key($request['headers'] ?? [], array_flip(['user-agent']));
    }
    $result['outside'] = Rclone::reveal($result['outside']);
    array_walk_recursive($result['outside'], function (mixed &$value): void {
        $value = is_string($value) ? preg_replace('/\.coolify-write-test-[a-z0-9]{12}/', '.coolify-write-test', $value) : $value;
    });

    return $result;
};

$size = ['match' => 'du -b', 'stdout' => "4096\t/data\n"];
$sftp = ['match' => 'sftp ', 'directories' => ['/backups', '/backups/db']];
$xml = ['Content-Type' => 'application/xml'];
$entry = fn (string $prop): string => '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/files/a%20b/x</d:href><d:propstat><d:prop>'.$prop.'</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>';
$folder = ['match' => 'PROPFIND http://dav.example.com/files/a%20b/', 'status' => 207, 'headers' => $xml, 'body' => $entry('<d:resourcetype><d:collection/></d:resourcetype>')];
$object = ['match' => 'PROPFIND http://dav.example.com/files/a%20b/data', 'status' => 207, 'headers' => $xml, 'body' => $entry('<d:resourcetype/><d:getcontentlength>4096</d:getcontentlength>')];
$missing = ['match' => 'PROPFIND http://dav.example.com/files/a%20b/data', 'status' => 404];
$put = ['match' => 'PUT ', 'status' => 201];
$delete = ['match' => 'DELETE ', 'status' => 204];
$dav = [$object, $folder, $put, $delete];

$ssh = fn (array $result): string => json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES);
$queued = fn (array $result): string => json_encode($result['queued']);
$execution = fn (array $result, string $kind = 'database'): array => array_values($result['rows']["scheduled_{$kind}_backup_executions"]['added'])[0];
$base = ['ssh' => [$sftp, $size], 'http' => $dav, 'outcome' => 'done', 'normalize' => $plain];
$database = fn (Closure $before, array $more = []): array => ['job' => DatabaseBackupJob::class, 'args' => ['backup' => ['model' => 'ScheduledDatabaseBackup', 'id' => 1], 'occurrenceUuid' => null], 'before' => $before,
    'check' => fn (array $result) => expect($execution($result))->toMatchArray(['status' => 'success', 's3_uploaded' => true])->and($ssh($result))->toContain('rclone --config /tmp/rclone.conf'), ...$base, ...$more];
$volume = fn (Closure $before, array $more = []): array => ['job' => VolumeBackupJob::class, 'args' => ['backup' => ['model' => 'ScheduledVolumeBackup', 'id' => 1], 'occurrenceUuid' => null, 'executionUuid' => null], 'before' => $before, 'seed' => $volumeSeed,
    'check' => fn (array $result) => expect($execution($result, 'volume'))->toMatchArray(['status' => 'success', 's3_uploaded' => true])->and($ssh($result))->toContain('rclone --config /tmp/rclone.conf'), ...$base, ...$more];
$warned = fn (string $text, string $kind = 'database'): Closure => fn (array $result) => expect($execution($result, $kind))->toMatchArray(['status' => 'success', 'local_storage_deleted' => false, 's3_uploaded' => false])->and($execution($result, $kind)['message'])->toContain($text);
$deletedCopies = fn (string $kind, int $count): Closure => fn (array $result) => expect($result['rows']["{$kind}_backup_s3_replicas"]['removed'] ?? [])->toHaveCount($count);
// The backup of today is on no storage, so only the old copies count.
$expire = fn (string $kind, int $days, array $storages, array $values = []): Closure => $all($set("scheduled_{$kind}_backups", ['retention_amount_s3' => 1] + $values), $history($kind, $days, $storages));
$keepOne = $set('scheduled_database_backups', ['database_backup_retention_amount_s3' => 1]);
$old = fn (int $day): string => "/data/coolify/backups/old/day $day/one.dmp";

return [
    'seed' => function () use ($databases, $storages): void {
        $databases();
        $storages();
    },

    'cases' => [
        // Uploads of databases.
        'uploads a backup through SFTP' => $database($copies('database', 11)),
        'uploads a backup through SFTP with a private key' => $database($copies('database', 14), ['check' => fn (array $result) => expect($ssh($result))->toContain('key_pem = ')]),
        'uploads a backup through FTPS' => $database($all($copies('database', 12), $ftps())),
        'warns when the FTPS storage has no such directory' => $database($all($copies('database', 12), $ftps(['directories' => []])), ['check' => $warned('Server denied you to change')]),
        'uploads a backup through WebDAV with sudo' => $database($all($copies('database', 13), fn () => DB::table('servers')->where('id', 0)->update(['user' => 'deploy']))),
        'uploads a backup to each kind of storage and removes the local file' => $database($all($copies('database', 11, 12, 13, 14), $ftps(), $set('scheduled_database_backups', ['disable_local_backup' => true]))),
        'removes the partial file of a failed upload' => $database($copies('database', 11), ['ssh' => [['match' => 'copyto', 'stderr' => 'no space for files secret/+11', 'exit_code' => 1], $sftp, $size],
            'check' => fn (array $result) => $warned('no space for')($result)->and($ssh($result))->toContain('pkill -x rclone', '.partial')]),
        'stops an upload that takes too long' => $database($copies('database', 13), ['ssh' => [['match' => 'copyto', 'exit_code' => 124], $size], 'check' => $warned('The backup timeout of')]),
        'warns when the container does not start' => $database($copies('database', 13), ['ssh' => [['match' => 'rclone/rclone', 'stderr' => 'no image', 'exit_code' => 125], $size], 'check' => $warned('no image')]),
        'warns without a saved host key' => $database($copies('database', 15), ['check' => $warned('The SFTP host key of this storage is not saved yet')]),
        'warns when the host key changed' => $database($copies('database', 11), ['ssh' => [['host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIB8eHRwbGhkYFxYVFBMSERAPDg0MCwoJCAcGBQQDAgEA'] + $sftp, $size], 'check' => $warned('The SSH host key of the SFTP server')]),
        'warns when the storage refuses the login' => $database($copies('database', 13), ['http' => [['match' => 'PROPFIND ', 'status' => 401]], 'check' => $warned('HTTP 401')]),

        // Retention of databases.
        'deletes old copies through SFTP' => $database($all($copies('database', 11), $keepOne, $history('database', 3, [11])), ['ssh' => [['files' => array_map($old, [1, 2]), 'sizes' => ['/backups/db'.$old(1) => 5, '/backups/db'.$old(2) => 5], 'refuse' => ['rmdir /backups/db/data/coolify/backups/old' => [4, 'Failure']]] + $sftp, $size],
            'check' => fn (array $result) => expect($ssh($result))->toContain('remove /backups/db/data/coolify/backups/old/day 1/one.dmp', 'rmdir /backups/db/data/coolify/backups/old/day 1')]),
        'deletes old copies through FTPS' => $database($all($copies('database', 12), $keepOne, $history('database', 3, [12]), $ftps(['directories' => ['/backups', '/backups/a b', ...array_map(fn (string $name): string => '/backups/a b/data'.$name, ['', '/coolify', '/coolify/backups', '/coolify/backups/old', '/coolify/backups/old/day 1', '/coolify/backups/old/day 2'])],
            'files' => ['/backups/a b'.$old(1) => 5, '/backups/a b'.$old(2) => 6], 'refuse' => ['RMD /backups/a b/data/coolify/backups/old' => '550 no']])), ['check' => fn (array $result) => expect($ssh($result))->toContain('DELE /backups/a b/data/coolify/backups/old/day 1/one.dmp')]),
        'deletes old copies through WebDAV' => $database($all($copies('database', 13), $keepOne, $history('database', 2, [13])), ['check' => fn (array $result) => expect(json_encode($result['outside']['http'], JSON_UNESCAPED_SLASHES))->toContain('day%201/one.dmp')]),
        'accepts old copies that are gone' => $database($all($copies('database', 13), $keepOne, $history('database', 2, [13])), ['http' => [$missing, ...$dav], 'check' => null]),
        'keeps the records of old copies that the storage refuses to delete' => $database($all($copies('database', 11), $keepOne, $history('database', 2, [11])), ['ssh' => [['sizes' => ['/backups/db'.$old(1) => 5], 'refuse' => ['remove /backups/db'.$old(1) => [3, 'Permission denied']]] + $sftp, $size],
            'check' => fn (array $result) => expect($result['rows']['database_backup_s3_replicas']['removed'] ?? [])->toBe([])]),

        // Volumes.
        'uploads a volume through SFTP without a stream' => $volume($all($copies('volume', 11), $set('scheduled_volume_backups', ['disable_local_backup' => true])), ['check' => fn (array $result) => expect($execution($result, 'volume'))->toMatchArray(['s3_uploaded' => true, 'local_storage_deleted' => true])]),
        'uploads a volume through WebDAV and FTPS' => $volume($all($copies('volume', 13, 12), $ftps())),
        'cleans up after a failed upload of a volume' => $volume($copies('volume', 13), ['ssh' => [['match' => 'copyto', 'stderr' => 'reset', 'exit_code' => 1], $size], 'check' => fn (array $result) => expect($execution($result, 'volume')['message'])->toContain('reset')]),
        'plans the cleanup of a volume that the storage refuses to delete' => $volume($copies('volume', 13), ['ssh' => [['match' => 'copyto', 'stderr' => 'reset', 'exit_code' => 1], $size], 'http' => [['status' => 403] + $delete, ...$dav],
            'check' => fn (array $result) => expect($execution($result, 'volume')['s3_cleanup_pending'])->toBeTrue()->and($queued($result))->toContain('VolumeBackupRecoveryJob')]),
        'deletes old volume copies through SFTP' => $volume($all($copies('volume', 11), $expire('volume', 3, [11])), ['check' => null]),
        'recovers a partial upload through WebDAV' => $volume($history('volume', 1, [13], ['status' => 'failed', 's3_cleanup_pending' => true], ['s3_uploaded' => null]), ['job' => VolumeBackupRecoveryJob::class, 'args' => ['execution' => ['model' => 'ScheduledVolumeBackupExecution', 'id' => 101]],
            'check' => fn (array $result) => expect($result['rows']['scheduled_volume_backup_executions']['changed'][101]['s3_cleanup_pending'])->toBe([true, false])]),
        'needs attention when the storage refuses a recovery' => $volume($history('volume', 1, [13], ['status' => 'failed', 's3_cleanup_pending' => true], ['s3_uploaded' => null]), ['job' => VolumeBackupRecoveryJob::class, 'args' => ['execution' => ['model' => 'ScheduledVolumeBackupExecution', 'id' => 101]],
            'http' => [['status' => 500] + $delete, ...$dav], 'check' => fn (array $result) => expect($queued($result))->toContain('RecoveryFailed')]),

        // The daily cleanup, a file download, and a deleted database.
        'enforces the retention of the instance through SFTP' => $database($all($copies('database', 11), $keepOne, $history('database', 3, [11])), ['job' => CleanupInstanceStuffsJob::class, 'args' => [], 'ssh' => [['sizes' => ['/backups/db'.$old(2) => 5]] + $sftp], 'check' => fn (array $result) => expect($ssh($result))->toContain('remove ')]),
        'deletes a file download through WebDAV' => $database(fn () => null, ['job' => DeleteFileDownloadJob::class, 'args' => ['s3StorageId' => 13, 'key' => 'coolify-file-downloads/one/my file+(1).txt'], 'check' => fn (array $result) => expect($result['outside']['http'])->toHaveCount(1)]),
        'deletes a database with its copies on each storage' => $database($all($copies('database', 11, 13), $history('database', 2, [11, 12, 13]), $ftps()), ['job' => DeleteResourceJob::class,
            'args' => ['resource' => ['model' => 'StandalonePostgresql', 'id' => 1], 'deleteVolumes' => true, 'deleteConnectedNetworks' => true, 'deleteConfigurations' => true, 'dockerCleanup' => false, 'deleteBackups' => true],
            'ssh' => [['sizes' => ['/backups/db'.$old(1) => 5]] + $sftp], 'check' => fn (array $result) => expect($result['rows']['scheduled_database_backups']['removed'])->toBe([1])]),
    ],
];
