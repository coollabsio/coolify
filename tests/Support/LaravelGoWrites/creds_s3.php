<?php

use App\Models\DatabaseBackupS3Replica;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\VolumeBackupS3Replica;
use Illuminate\Support\Facades\DB;
use phpseclib3\Crypt\EC;
use Symfony\Component\Process\Process;
use Tests\Support\LaravelGoWrites\Support\Calls;

/** The FTPS stub of both runs, with its port. It logs to the directory of the stub ssh. */
$ftps = function (array $rules): int {
    static $server = null, $port = 0;
    // OutsideWorld puts its directory first.
    $directory = explode(':', (string) getenv('PATH'))[0];
    if ($server === null) {
        $server = new Process([PHP_BINARY, dirname(__DIR__).'/LaravelGoStubs/ftps-server.php', "$directory/ftps-port", (string) getenv('LARAVEL_GO_CERTIFICATE'), $directory], timeout: null);
        $server->disableOutput()->start();
        for ($i = 0; $i < 250 && ! is_file("$directory/ftps-port"); $i++) {
            usleep(20_000);
        }
        $port = (int) file_get_contents("$directory/ftps-port");
    }
    file_put_contents("$directory/ftps.json", json_encode($rules, JSON_THROW_ON_ERROR));

    return $port;
};

return [
    'fixtures' => function (object $f): void {
        $key = fn (string $uuid, object $side, bool $git = false) => PrivateKey::factory()->create(['uuid' => $uuid, 'team_id' => $side->team->id, 'is_git_related' => $git, 'private_key' => EC::createKey('Ed25519')->toString('OpenSSH')]);
        [$login] = [$key('store-login', $f), $key('store-git', $f, true), $key('other-key', $f->other)];
        $storage = fn (string $uuid, string $type, array $more = [], ?object $side = null) => S3Storage::forceCreate($more + ['uuid' => $uuid, 'name' => $uuid, 'type' => $type, 'region' => 'eu', 'key' => 'login', 'secret' => 'store-secret',
            'bucket' => $type === 's3' ? 'bucket' : null, 'endpoint' => ['s3' => 'http://s3.example.com', 'sftp' => 'sftp://files.example.com:2222/backups/db', 'ftps' => 'ftps://files.example.com', 'webdav' => 'http://dav.example.com/files/a%20b/'][$type],
            'team_id' => ($side ?? $f)->team->id, 'is_usable' => true]);
        $f->storages = [];
        foreach (['s3', 'sftp', 'ftps', 'webdav'] as $type) {
            $f->storages[$type] = $storage("store-$type", $type);
        }
        $storage('store-pinned', 'sftp', ['sftp_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f', 'private_key_id' => $login->id, 'secret' => '']);
        $storage('store-legacy', 'webdav', ['endpoint' => 'http://user:pass@dav.example.com/x']);
        $storage('other-storage', 's3', side: $f->other);

        // Schedules and copies that use the storages, for a delete
        [$one, $two] = [$f->storages['s3'], $f->storages['webdav']];
        foreach (['both' => [$one, $two], 'only' => [$one], 'free' => [$two], 'column' => []] as $name => $storages) {
            $volume = (new LocalPersistentVolume)->forceFill(['uuid' => "store-disk-$name", 'name' => "store-disk-$name", 'mount_path' => "/$name", 'resource_id' => $f->application->id, 'resource_type' => $f->application->getMorphClass()]);
            $volume->saveQuietly();
            $more = ['save_s3' => true, 's3_storage_id' => $name === 'column' ? $one->id : $storages[0]->id, 'team_id' => $f->team->id, 'frequency' => 'daily'];
            $schedule = ScheduledDatabaseBackup::forceCreate($more + ['uuid' => "store-db-$name", 'database_id' => $f->database->id, 'database_type' => $f->database->getMorphClass()]);
            $volumes = ScheduledVolumeBackup::forceCreate($more + ['uuid' => "store-volume-$name", 'backupable_type' => LocalPersistentVolume::class, 'backupable_id' => $volume->id]);
            foreach ([[$schedule, ScheduledDatabaseBackupExecution::class, 'scheduled_database_backup_id', DatabaseBackupS3Replica::class], [$volumes, ScheduledVolumeBackupExecution::class, 'scheduled_volume_backup_id', VolumeBackupS3Replica::class]] as [$backup, $class, $column, $replica]) {
                $backup->s3Storages()->sync(array_map(fn (S3Storage $storage): int => $storage->id, $storages));
                foreach ([[], ['s3_uploaded' => false], ['s3_storage_deleted' => true]] as $number => $copy) {
                    $pending = $replica === VolumeBackupS3Replica::class ? ['s3_cleanup_pending' => true] : [];
                    $execution = $class::forceCreate($pending + ['uuid' => "$backup->uuid-$number", $column => $backup->id, 'status' => 'success', 'filename' => "/data/$number.tar.gz", 's3_uploaded' => true]);
                    foreach ($storages as $storage) {
                        $replica::forceCreate($copy + ['execution_id' => $execution->id, 's3_storage_id' => $storage->id, 's3_uploaded' => true]);
                    }
                }
            }
        }
        InstanceSettings::find(0)->update(['webhook_allow_localhost' => true, 'webhook_allowed_internal_hosts' => ['localhost', '10.9.0.0/16'], 'fqdn' => 'https://coolify.example.com']);
    },
    'run' => function (object $f, Calls $call) use ($ftps): void {
        // Symfony gives the Go process only the variables that are also in $_ENV.
        putenv('RESEND_BASE_URL='.$_ENV['RESEND_BASE_URL'] = 'http://api.resend.com');
        $path = '/api/v1/s3-storages';
        $s3 = ['name' => 'Bucket', 'endpoint' => 'https://s3.example.com', 'bucket' => 'bucket', 'region' => 'eu', 'key' => 'key', 'secret' => 'secret'];
        $login = ['name' => 'Files', 'key' => 'login', 'secret' => 'secret'];
        $sftp = ['type' => 'sftp', 'endpoint' => 'sftp://files.example.com/x'] + $login;
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedResource' => 403] as $role => $status) {
            $call('POST', $path, $s3, $status, $role);
            $call('POST', $path, null, $status, $role);
            $call('PATCH', "$path/store-s3", ['name' => 'x'], $status, $role);
            $call('POST', "$path/store-s3/validate", null, $status, $role);
            $call('DELETE', "$path/store-s3", null, $status, $role);
        }
        foreach (['PATCH' => '', 'DELETE' => '', 'POST' => '/validate'] as $method => $end) {
            $call($method, "$path/other-storage$end", ['name' => 'x'], 404);
            $call($method, "$path/store-s3$end", ['name' => 'x'], 404, 'foreign');
            $call($method, "$path/missing$end", ['name' => 'x'], 404);
        }
        $call('DELETE', "$path/store-s3", null, 403, 'write');
        $call('PATCH', "$path/missing", null, 400);

        // Validation
        $call('POST', $path, null, 400);
        $call('POST', $path, '{"name":', 400);
        $call('POST', $path, ['extra' => 1], 422);
        $call('POST', "$path?name=query", array_diff_key($sftp, ['name' => 1]), 422);
        $wrong = ['name' => '<x>', 'description' => ['x'], 'endpoint' => 'http://10.0.0.1', 'bucket' => 'a..b', 'region' => 5, 'key' => str_repeat('k', 256), 'secret' => ['x'], 'use_path_style_endpoint' => 'x', 'skip_tls_verification' => 5, 'is_usable' => null, 'private_key_uuid' => 'other-key', 'team_id' => 1, 'sftp_host_key' => 'x', 'unusable_email_sent' => true];
        foreach (['s3', 'sftp', 'ftps', 'webdav', 'S3', '', 5, ['sftp'], null, true] as $type) {
            foreach ([[], $wrong, ['name' => '', 'endpoint' => 5, 'bucket' => 5, 'region' => '', 'key' => "a\"b\n", 'secret' => '', 'private_key_uuid' => ['store-login']]] as $body) {
                $call('POST', $path, ['type' => $type] + $body, 422);
            }
        }
        foreach (['store-s3', 'store-sftp', 'store-ftps', 'store-webdav'] as $uuid) {
            foreach ([$wrong, ['type' => 'webdav'], ['name' => '', 'endpoint' => '', 'bucket' => '', 'region' => null, 'key' => null, 'secret' => 5, 'private_key_uuid' => 'store-git', 'is_usable' => 'yes']] as $body) {
                $call('PATCH', "$path/$uuid", $body, 422);
            }
        }
        foreach (['s3', 'sftp', 'ftps', 'webdav'] as $type) {
            $scheme = ['s3' => 'https', 'webdav' => 'https'][$type] ?? $type;
            foreach (['user:pass@files.example.com', 'user@files.example.com/x', ':pass@files.example.com', '@files.example.com', 'files.example.com/a%0Ab', 'files.example.com/a%', 'files.example.com.', 'x', '127.0.0.1:1', '[::1]/x', '169.254.169.254/', 'files.invalid/x@y', 'files.example.com/{x}', "files.example.com/\x07", str_repeat('a', 250).'.example.com'] as $rest) {
                $call('POST', $path, ['type' => $type, 'endpoint' => "$scheme://$rest"], 422);
            }
            $call('POST', $path, ['type' => $type, 'endpoint' => 'gopher://files.example.com'], 422);
        }

        // An intended difference: Go tests the connection of a usable storage, so these storages are not usable. The case go_rules checks the test.
        DB::table('s3_storages')->update(['is_usable' => false]);

        // Create
        $call('POST', $path, $s3, 201);
        $call('POST', $path, ['type' => null] + $s3, 422);
        $call('POST', $path, ['type' => 's3', 'description' => 'Text', 'key' => " key\n", 'secret' => " \tsecret ", 'endpoint' => 'https://bucket.oss-eu.aliyuncs.com', 'bucket' => ' My-Bucket ', 'region' => ' eu '] + $s3, 201);
        foreach (['https://Bucket.OSS-eu.aliyuncs.com', 'https://aliyuncs.com', 'https://notaliyuncs.com', 'https://cos.myqcloud.com:8443/x', 'https://tos.volces.com', 'https://tos.bytepluses.com'] as $endpoint) {
            $call('POST', $path, ['endpoint' => $endpoint, 'skip_tls_verification' => true, 'description' => 'Text', 'key' => ' key ', 'secret' => " secret\t"] + $s3, 201);
        }
        $call('POST', $path, ['use_path_style_endpoint' => false, 'is_usable' => 0, 'description' => null] + $s3, 201);
        $call('POST', $path, ['use_path_style_endpoint' => '1', 'skip_tls_verification' => '0', 'is_usable' => '0'] + $s3, 201, 'write');
        $call('POST', $path, $sftp, 201);
        $call('POST', $path, ['private_key_uuid' => 'store-login'] + $sftp, 201);
        $call('POST', $path, ['private_key_uuid' => 'store-login', 'secret' => null] + $sftp, 201);
        $call('POST', $path, ['private_key_uuid' => null] + $sftp, 201);
        $call('POST', $path, ['private_key_uuid' => null, 'secret' => ''] + $sftp, 422);
        $call('POST', $path, array_diff_key($sftp, ['secret' => 1]), 422);
        $call('POST', $path, ['private_key_uuid' => 'store-git'] + $sftp, 422);
        $call('POST', $path, ['type' => 'ftps', 'endpoint' => 'ftps://files.example.com/x'] + $login, 201);
        $call('POST', $path, ['type' => 'webdav', 'endpoint' => 'https://dav.example.com/x'] + $login, 201);
        $call('POST', $path, ['bucket' => 'x', 'type' => 'webdav', 'endpoint' => 'https://dav.example.com/x'] + $login, 422);

        // Update
        $call('PATCH', "$path/store-s3", ['name' => 'New', 'description' => 'Text', 'is_usable' => false, 'bucket' => ' other ', 'region' => 'us', 'key' => ' new ', 'secret' => 'new', 'use_path_style_endpoint' => false, 'skip_tls_verification' => true], 200);
        $call('PATCH', "$path/store-s3", ['skip_tls_verification' => true, 'name' => 'New', 'description' => 'Text', 'is_usable' => false, 'bucket' => 'other', 'region' => ' us ', 'key' => ' new ', 'secret' => 'new', 'use_path_style_endpoint' => false], 200);
        $call('PATCH', "$path/store-s3", ['description' => null, 'endpoint' => ' https://s3.example.com/ '], 200);
        $call('PATCH', "$path/store-s3", ['description' => null, 'endpoint' => 'https://s3.example.com/'], 200, 'write');
        $call('PATCH', "$path/store-s3", ['is_usable' => '0'], 200);
        $call('PATCH', "$path/store-s3", '{}', 400);
        $call('PATCH', "$path/store-pinned", ['endpoint' => 'sftp://files.example.com:2222/other'], 200);
        $call('PATCH', "$path/store-pinned", ['endpoint' => 'sftp://FILES.example.com:2222/other', 'is_usable' => false], 200);
        $call('PATCH', "$path/store-pinned", ['endpoint' => 'sftp://files.example.com/other', 'is_usable' => false], 200);
        $call('PATCH', "$path/store-pinned", ['private_key_uuid' => null], 422);
        $call('PATCH', "$path/store-pinned", ['private_key_uuid' => '', 'secret' => null], 422);
        $call('PATCH', "$path/store-pinned", ['secret' => ''], 200);
        $call('PATCH', "$path/store-pinned", ['secret' => 'password'], 200);
        $call('PATCH', "$path/store-pinned", ['private_key_uuid' => null], 200);
        $call('PATCH', "$path/store-pinned", ['private_key_uuid' => 'store-login', 'secret' => 'x', 'name' => 'Pinned'], 200);
        $call('PATCH', "$path/store-ftps", ['secret' => 'new', 'key' => 'other'], 200);
        $call('PATCH', "$path/store-legacy", ['endpoint' => 'http://user:pass@dav.example.com/x', 'name' => 'Kept'], 200);
        $call('PATCH', "$path/store-legacy", ['endpoint' => 'http://user:pass@dav.example.com/y'], 422);

        DB::table('s3_storages')->update(['is_usable' => true]);
        $set = fn (string $uuid, array $values) => DB::table('s3_storages')->where('uuid', $uuid)->update($values);
        $validate = fn (string $uuid, array $ssh = [], array $http = [], string $role = 'root') => [$call->outside($ssh, $http), $call('POST', "$path/$uuid/validate", null, 200, $role)];
        $xml = ['Content-Type' => 'application/xml'];

        // Validate S3
        $set('store-s3', ['endpoint' => 'http://s3.example.com', 'use_path_style_endpoint' => true, 'is_usable' => false, 'unusable_email_sent' => true]);
        $listing = ['headers' => $xml, 'body' => '<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>other</Name><KeyCount>0</KeyCount><IsTruncated>false</IsTruncated></ListBucketResult>'];
        $error = fn (int $status, string $code, string $message): array => ['status' => $status, 'headers' => $xml, 'body' => "<?xml version=\"1.0\"?><Error><Code>$code</Code><Message>$message</Message></Error>"];
        $validate('store-s3', [], [['match' => 'list-type=2'] + $listing]);
        $validate('store-s3', [], [['match' => 'list-type=2'] + $listing], 'write');
        $validate('store-s3', [], [['match' => 'list-type=2'] + $error(403, 'AccessDenied', 'Access Denied.')]);
        $validate('store-s3', [], [['match' => 'http://s3.example.com/other'] + $error(403, 'SecondLevelDomainForbidden', 'Use virtual hosted style.'), ['match' => 'list-type=2'] + $listing]);
        $set('store-s3', ['endpoint' => 'http://10.0.0.1', 'is_usable' => true]);
        $validate('store-s3');
        $set('store-s3', ['endpoint' => 'http://s3.example.com', 'bucket' => 'a..b']);
        $validate('store-s3');
        $set('store-s3', ['bucket' => null]);
        $validate('store-s3');

        // Validate WebDAV
        $multi = ['match' => 'PROPFIND ', 'status' => 207, 'headers' => $xml, 'body' => '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/files/a%20b/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>'];
        $put = ['match' => 'PUT ', 'status' => 201];
        $delete = ['match' => 'DELETE ', 'status' => 204];
        $validate('store-webdav', [], [$multi, $put, $delete]);
        $validate('store-webdav', [], [$multi, $put, ['status' => 403] + $delete]);
        $validate('store-webdav', [], [$multi, ['status' => 507] + $put]);
        foreach ([['status' => 401], ['status' => 404], ['status' => 500], ['status' => 301, 'headers' => ['Location' => 'http://10.0.0.1/']], ['body' => 'not xml'], ['body' => '<d:multistatus xmlns:d="DAV:"></d:multistatus>'], ['body' => '<html><body/></html>']] as $reply) {
            $validate('store-webdav', [], [$reply + $multi, $put, $delete]);
        }
        $validate('store-legacy', [], [$multi, $put, $delete]);
        $set('store-webdav', ['endpoint' => 'http://10.0.0.1/']);
        $validate('store-webdav');

        // Validate SFTP
        $all = ['match' => 'sftp '];
        $exists = ['directories' => ['/backups', '/backups/db']] + $all;
        $validate('store-sftp', [['stderr' => "ssh: connect to host 93.184.216.34 port 2222: Connection refused\r\n", 'exit_code' => 255] + $all]);
        $validate('store-sftp', [['stderr' => "** note\r\nlogin@93.184.216.34: Permission denied (password).\r\n", 'exit_code' => 255] + $all]);
        $validate('store-sftp', [['exit_code' => 255] + $all]);
        $validate('store-sftp', [['version' => 2] + $all]);
        $validate('store-sftp', [['host_key' => "\n"] + $all]);
        $validate('store-sftp', [['lose' => 'opendir /backups/db'] + $all]);
        $validate('store-sftp', [['refuse' => ['opendir /backups/db' => [3, 'Permission denied']]] + $all]);
        $set('store-sftp', ['sftp_host_key' => null]);
        $validate('store-sftp', [['refuse' => ['mkdir /backups' => [3, 'Permission denied']]] + $all]);
        $set('store-sftp', ['sftp_host_key' => null]);
        $validate('store-sftp', [$all]);
        $validate('store-sftp', [$exists]);
        $validate('store-sftp', [['host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIB8eHRwbGhkYFxYVFBMSERAPDg0MCwoJCAcGBQQDAgEA'] + $exists]);
        $validate('store-sftp', [['stderr' => "Unable to negotiate with 93.184.216.34 port 2222: no matching host key type found. Their offer: ssh-rsa\r\n", 'exit_code' => 255] + $all]);
        $validate('store-sftp', [['files' => ['/backups/db']] + $all]);
        $validate('store-sftp', [['refuse' => ['open /backups/db/<file>' => [4, 'Failure']]] + $exists]);
        $validate('store-sftp', [['refuse' => ['write handle /backups/db/<file>' => [4, 'No space left']]] + $exists]);
        $validate('store-sftp', [['refuse' => ['remove /backups/db/<file>' => [3, '']]] + $exists]);
        $set('store-pinned', ['sftp_host_key' => 'ssh-rsa AAAA', 'endpoint' => 'sftp://files.example.com']);
        $validate('store-pinned', [['host_key' => 'ssh-rsa AAAA'] + $all]);
        $set('store-pinned', ['sftp_host_key' => 'broken']);
        $validate('store-pinned', [$all]);
        $set('store-pinned', ['sftp_host_key' => null, 'private_key_id' => DB::table('private_keys')->where('uuid', 'other-key')->value('id')]);
        $validate('store-pinned', [$all]);
        $set('store-pinned', ['private_key_id' => null, 'endpoint' => 'sftp://files.example.com/']);
        $validate('store-pinned', [$all]);
        $set('store-sftp', ['endpoint' => 'sftp://10.0.0.1/x']);
        $validate('store-sftp', [$all]);

        // Validate FTPS
        $port = $ftps([]);
        foreach (['', '/', '/backups/a%20b', '//backups'] as $directory) {
            $set('store-ftps', ['endpoint' => "ftps://localhost:$port$directory", 'is_usable' => false]);
            $ftps([]);
            $validate('store-ftps');
            $ftps(['directories' => ['/backups', '/backups/a b']]);
            $validate('store-ftps');
        }
        foreach (['PASS '.'new' => '530 Login incorrect', 'AUTH SSL' => '500 no', 'PROT P' => '536 no', 'STOR <file>' => '553 no', 'NLST' => '450 No files', 'DELE /backups/<file>' => '550 no', 'CWD backups' => '550 no'] as $command => $reply) {
            $ftps(['directories' => ['/backups'], 'refuse' => [$command => $reply]]);
            $validate('store-ftps');
        }
        $set('store-ftps', ['endpoint' => "ftps://127.0.0.1:$port/"]);
        $validate('store-ftps');

        // The mail about a storage that stopped working
        InstanceSettings::find(0)->update(['resend_enabled' => true, 'resend_api_key' => 're_1', 'smtp_from_address' => 'coolify@example.com', 'smtp_from_name' => 'My "Coolify"', 'resend_from_address' => 'coolify@example.com', 'resend_from_name' => 'My "Coolify"']);
        $mail = ['match' => 'api.resend.com', 'body' => ['id' => 'one']];
        $denied = ['match' => 'list-type=2'] + $error(403, 'AccessDenied', 'Access <b>Denied</b>.');
        DB::table('s3_storages')->update(['unusable_email_sent' => false, 'is_usable' => true]);
        $set('store-s3', ['bucket' => 'bucket', 'name' => 'A & "B" *c*']);
        $call->mayLog('cannot send the connection error of storage');
        $validate('store-s3', [], [['status' => 500, 'body' => ['message' => 'no']] + $mail, $denied]);
        $call->mayLog();
        $validate('store-s3', [], [$mail, $denied]);
        $validate('store-s3', [], [$mail, $denied]);
        $set('store-sftp', ['endpoint' => 'sftp://files.example.com/x']);
        $validate('store-sftp', [['stderr' => "ssh: connect to host 93.184.216.34 port 22: Connection timed out\r\n", 'exit_code' => 255] + $all], [$mail]);
        $call->outside();
        InstanceSettings::find(0)->update(['resend_enabled' => false]);

        // Delete
        $call('DELETE', "$path/store-s3", null, 200);
        $call('DELETE', "$path/store-s3", null, 404);
        $call('DELETE', "$path/store-webdav", null, 200);
        $call->withOtherUuid('DELETE', "$path/store-pinned", 'store-sftp', null);
        putenv('RESEND_BASE_URL');
        unset($_ENV['RESEND_BASE_URL']);
    },
];
