<?php

use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\SwarmDocker;
use App\Support\ResourceStartActivity;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Spatie\Activitylog\Models\Activity;
use Tests\Support\LaravelGoStubs\FtpsServer;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

$upload = '6f0d1a52-6d0d-4b63-9a53-1f1a2b3c4d5e';

$zip = function (array $files): string {
    $path = tempnam(sys_get_temp_dir(), 'import-case-');
    $zip = new ZipArchive;
    $zip->open($path, ZipArchive::OVERWRITE);
    foreach ($files as $name => $content) {
        $zip->addFromString($name, $content);
        $zip->setMtimeName($name, 1767225600);
    }
    $zip->close();
    $content = file_get_contents($path);
    unlink($path);

    return $content;
};

return [
    'fixtures' => function (object $f): void {
        foreach (['mysql', 'mariadb', 'mongodb', 'influxdb', 'redis'] as $kind) {
            $f->$kind = Fixtures::database($f, $kind, ['status' => 'running:healthy']);
        }
        $f->sqlite = Fixtures::database($f, 'sqlite', ['status' => 'running:healthy', 'sqlite_databases' => 'main.db, main.db.old,app']);
        $f->supabase = Fixtures::database($f, 'postgresql', ['uuid' => 'store-supabase', 'status' => 'running', 'image' => 'supabase/postgres:15']);
        $f->stopped = Fixtures::database($f, 'postgresql', ['uuid' => 'store-stopped']);
        $f->database->update(['status' => 'running:healthy']);
        $f->server->update(['private_key_id' => PrivateKey::factory()->create(['uuid' => 'store-key', 'team_id' => $f->team->id])->id]);
        $s3 = fn (int $team, string $uuid, array $more = []) => S3Storage::forceCreate($more + ['uuid' => $uuid, 'name' => $uuid, 'region' => 'eu-central-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'bucket', 'endpoint' => 'http://93.184.216.34', 'team_id' => $team, 'is_usable' => true]);
        $f->s3 = $s3($f->team->id, 'store-s3');
        $s3($f->team->id, 'store-unusable', ['is_usable' => false]);
        $s3($f->team->id, 'store-bucket', ['bucket' => 'a..b']);
        $s3($f->team->id, 'store-curl', ['endpoint' => 'http://93.184.216.34/storage/v1/s3', 'skip_tls_verification' => true]);
        $s3($f->team->id, 'store-hosted', ['endpoint' => 'http://storage.example.com', 'use_path_style_endpoint' => false, 'skip_tls_verification' => true]);
        $s3($f->other->team->id, 'other-s3');
        $files = ['key' => 'login', 'secret' => 'files secret', 'bucket' => null];
        $s3($f->team->id, 'store-sftp', ['type' => 'sftp', 'endpoint' => 'sftp://files.example.com:2222/backups', 'sftp_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f'] + $files);
        $s3($f->team->id, 'store-unpinned', ['type' => 'sftp', 'endpoint' => 'sftp://files.example.com'] + $files);
        $s3($f->team->id, 'store-ftps', ['type' => 'ftps', 'endpoint' => 'ftps://files.example.com'] + $files);
        $s3($f->team->id, 'store-webdav', ['type' => 'webdav', 'endpoint' => 'http://dav.example.com/files'] + $files);
    },
    'run' => function (object $f, Calls $call) use ($upload, $zip): void {
        $call->random(['operation_uuid', 'operationUuid']);
        $call->mayLog('No such file', 'AWS HTTP error', 'Unable to parse error information', ': lost', 'The SFTP host key of this storage', 'The file does not exist or the server', 'The WebDAV server answered with');
        $url = fn (object $database): string => "/api/v1/databases/$database->uuid/imports";
        $own = "/data/coolify/backups/databases/store-{$f->team->id}/any-{$f->database->uuid}/pg-dump.dmp";
        $server = ['source' => 'server', 'path' => '/backups/dump.sql'];
        $room = [['match' => 'docker info', 'stdout' => '/var/lib/docker'], ['match' => 'df -Pk', 'stdout' => "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/a 1 1 99999999 1% /\n/dev/b 1 1 88888888 1% /var"]];
        $file = fn (string $magic = ' 50 47 44 4d 50 01', string $size = '4096'): array => [['match' => 'stat -c', 'stdout' => $size], ['match' => 'od -An', 'stdout' => $magic], ...$room];

        // Access
        $call->outside($file());
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404, 'scopedResource' => 404] as $role => $status) {
            $call('POST', $url($f->database), $server, $status, $role);
        }
        $call('POST', $url($f->other->database), $server, 404);
        $call('POST', '/api/v1/databases/missing/imports', $server, 404);
        $call('POST', '/api/v1/databases/missing/imports', ['uuid' => $f->database->uuid] + $server, 404);
        $call('POST', $url($f->database), [], 422, 'write');
        $call('POST', $url($f->database), $server, 403, 'granted');
        $call('POST', $url($f->database), ['path' => str_replace("-{$f->team->id}/", '-999/', $own)] + $server, 403, 'granted');
        $call('POST', $url($f->database), ['path' => "$own/x"] + $server, 403, 'granted');
        $call('POST', $url($f->mysql), ['path' => $own] + $server, 403, 'granted');
        $call('POST', $url($f->database), ['source' => 's3', 's3_storage_uuid' => 'store-s3', 'path' => 'other/dump.dmp'], 403, 'granted');
        $call('POST', $url($f->database), ['path' => $own] + $server, 202, 'granted');
        Activity::query()->delete();

        // Validation
        foreach ([
            [], ['source' => 'ftp'], ['source' => 'upload'], ['source' => 'upload', 'upload_id' => 'x'], ['source' => 'upload', 'upload_id' => $upload, 'path' => '/a', 's3_storage_uuid' => 'store-s3'],
            ['source' => 'server'], ['source' => 'server', 'path' => ['a']], ['source' => 'server', 'path' => '/'.str_repeat('a', 4096)], ['source' => 'server', 'path' => '/a', 'upload_id' => $upload, 's3_storage_uuid' => 'x'],
            ['source' => 's3'], ['source' => 's3', 's3_storage_uuid' => 5, 'path' => 'a'], ['dump_all' => 'yes', 'replace_existing' => 2, 'keep_owners' => null, 'restore_mysql_users' => [], 'sqlite_database' => null] + $server,
            ['sqlite_database' => str_repeat('a', 256), 'extra' => 1, 'uuid' => 'x'] + $server, ['extra' => 1] + $server,
        ] as $body) {
            $call('POST', $url($f->database), $body, 422);
        }
        $call('POST', $url($f->database), '{"source":', 422);
        $call('POST', $url($f->database), null, 422);
        foreach (['relative.sql', '/a/../b.sql', '/a;b', '/a b"', "/a\nb", '/a$b', "/a'b"] as $path) {
            $call('POST', $url($f->database), ['path' => $path] + $server, 422);
        }

        // State
        $call('POST', $url($f->stopped), $server, 422);
        $call('POST', $url($f->redis), $server, 422);
        $call('POST', $url($f->sqlite), ['sqlite_database' => 'other.db'] + $server, 422);
        Cache::put('database-operation-pending:'.$f->database->uuid, 'someone', 600);
        $call('POST', $url($f->database), $server, 409);
        Cache::forget('database-operation-pending:'.$f->database->uuid);
        $lock = Cache::lock('database-import:'.$f->database->uuid, 600);
        $lock->get();
        $call('POST', $url($f->database), $server, 409);
        $lock->release();
        $activity = fn (string $operation, int $team, string $at, array $more = []) => Activity::forceCreate(['log_name' => 'default', 'description' => '[]', 'created_at' => $at, 'updated_at' => $at,
            'properties' => $more + ['type_uuid' => $f->database->uuid, 'operation' => $operation, 'status' => 'in_progress', 'team_id' => $team]]);
        foreach ([ResourceStartActivity::DATABASE_IMPORT_OPERATION, ResourceStartActivity::DATABASE_START_OPERATION] as $operation) {
            $activity($operation, $f->team->id, '2026-02-03 08:00:00');
            $activity($operation, $f->team->id, '2026-02-01 04:00:00');
            $call('POST', $url($f->database), $server, 409);
            Activity::query()->delete();
            $activity($operation, $f->other->team->id, '2026-02-03 08:00:00');
            $activity($operation, $f->team->id, '2026-02-01 04:00:00', ['cleanup' => ['container' => 'x', 'serverId' => $f->server->id, 'operationUuid' => $upload]]);
            $call('POST', $url($f->database), $server, 202);
            Activity::query()->delete();
        }

        // Files on the server
        $import = function (object $database, array $body, int $status = 202, string $role = 'root') use ($call, $url): void {
            $call('POST', $url($database), $body, $status, $role);
            Activity::query()->delete();
        };
        $import($f->database, ['replace_existing' => true, 'path' => '/backups/ä b.sql'] + $server);
        $import($f->database, ['keep_owners' => true] + $server);
        $import($f->database, ['replace_existing' => '1', 'keep_owners' => 1] + $server);
        $import($f->database, ['dump_all' => true] + $server);
        $import($f->supabase, $server);
        $import($f->supabase, ['dump_all' => true] + $server);
        foreach ([$f->mysql, $f->mariadb] as $database) {
            foreach ([[], ['dump_all' => true], ['dump_all' => true, 'restore_mysql_users' => true], ['restore_mysql_users' => true]] as $options) {
                $import($database, $options + $server);
            }
        }
        $import($f->mongodb, $server);
        $import($f->mongodb, ['replace_existing' => true] + $server);
        $import($f->influxdb, $server);
        foreach (['/backups/dump.sql', '/backups/app.gz', '/backups/main.db', '/backups/main.db.old.gz', '/backups/sqlite-backup-app-2026.db'] as $path) {
            $import($f->sqlite, ['path' => $path] + $server);
        }
        $import($f->sqlite, ['sqlite_database' => 'app', 'path' => '/backups/main.db'] + $server);
        foreach ([' 42 5a 68 39 31 41', " fd 37 7a 58 5a 00\n", ' 50 4b 03 04 14 00', ' 1f 8b 08 00 00 00', ''] as $magic) {
            $call->outside($file($magic));
            $import($f->database, $server);
        }
        $call->outside([['match' => 'docker run', 'exit_code' => 1, 'stderr' => 'no image'], ...$file(' 42 5a 68 39 31 41')]);
        $import($f->database, $server, 422);
        foreach (['0', '', 'x', '10737418241'] as $size) {
            $call->outside($file(size: $size));
            $import($f->database, $server, 422);
        }
        $call->outside($file(size: '10737418240'));
        $import($f->database, $server);
        $call->outside($file(size: '53687091200'));
        $import($f->database, $server, 422);
        foreach (["Filesystem 1024-blocks Used Available\n/dev/a 1 1 1048583", "Filesystem 1024-blocks Used Available\n/dev/a 1 1 9999999\n/dev/b 1 1 500000"] as $free) {
            $call->outside([['match' => 'df -Pk', 'stdout' => $free], ...$file()]);
            $import($f->database, $server, 507);
        }
        foreach (["Filesystem 1024-blocks Used Available\n/dev/a 1 1 1048584", "Filesystem\n/dev/a 1 1 -", ''] as $free) {
            $call->outside([['match' => 'docker info', 'stdout' => '/var/lib/my docker'], ['match' => 'df -Pk', 'stdout' => $free], ...$file()]);
            $import($f->database, $server);
        }
        $call->outside([['match' => 'stat -c', 'exit_code' => 1, 'stderr' => 'No such file']]);
        $import($f->database, $server, 500);

        // S3
        $s3 = ['source' => 's3', 's3_storage_uuid' => 'store-s3', 'path' => '/dumps/a b.sql.gz'];
        $object = fn (int $size = 4096): array => [['match' => 'HEAD ', 'status' => 200, 'headers' => ['Content-Length' => $size]]];
        $call->outside($room, $object());
        $import($f->database, $s3);
        $import($f->database, ['s3_storage_uuid' => (string) $f->s3->id] + $s3);
        $import($f->mysql, ['s3_storage_uuid' => 'store-hosted', 'dump_all' => true] + $s3);
        $import($f->sqlite, ['path' => 'x/app.db'] + $s3);
        $import($f->database, ['path' => $own] + $s3, 202, 'granted');
        foreach (['other-s3', 'store-unusable', 'store-bucket', 'missing', '-1'] as $uuid) {
            $import($f->database, ['s3_storage_uuid' => $uuid] + $s3, 422);
        }
        foreach (['/', 'a', 'a.txt', '.sql', 'a..sql', 'a.php.sql', 'a.sql.php', 'dir.sh/a`b.sql', 'dir/a.sh.gz'] as $path) {
            $import($f->database, ['path' => $path] + $s3, 422);
        }
        foreach (['dir.sh/a.SQL', 'a.0.tar.gz', 'a.dump', 'a.archive.gz'] as $path) {
            $import($f->database, ['path' => $path] + $s3);
        }
        $call->outside($room, $object(10737418241));
        $import($f->database, $s3, 422);
        $call->outside([['match' => 'df -Pk', 'stdout' => "x\n/dev/a 1 1 5"]], $object());
        $import($f->database, $s3, 507);
        $list = fn (string $content): array => [['match' => 'HEAD ', 'status' => 404], ['match' => 'list-type=2', 'body' => "<?xml version=\"1.0\"?><ListBucketResult><Name>bucket</Name>$content</ListBucketResult>"]];
        $call->outside($room, $list(''));
        $import($f->database, $s3, 422);
        $call->outside($room, $list('<Contents><Key>dumps/a b.sql.gz/x</Key></Contents>'));
        $import($f->database, $s3, 500);
        $call->outside($room, [['match' => 'HEAD ', 'status' => 403]]);
        $import($f->database, $s3, 500);
        foreach (['docker run', 'mc alias'] as $step) {
            $call->outside([['match' => $step, 'exit_code' => 1, 'stderr' => 'failed'], ...$room], $object());
            $import($f->database, $s3, 422);
        }

        // SFTP, FTPS and WebDAV
        $xml = fn (string $prop): array => ['match' => 'PROPFIND ', 'status' => 207, 'headers' => ['Content-Type' => 'application/xml'],
            'body' => '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/x</d:href><d:propstat><d:prop>'.$prop.'</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>'];
        $found = $xml('<d:resourcetype/><d:getcontentlength>4096</d:getcontentlength>');
        $sftp = fn (int $size = 4096): array => [['match' => 'sftp ', 'sizes' => ['/backups/dumps/a b.sql.gz' => $size]]];
        $from = fn (string $uuid): array => ['s3_storage_uuid' => $uuid] + $s3;
        $call->outside([...$room, ...$sftp()], [$found]);
        $import($f->database, $from('store-sftp'));
        $import($f->database, $from('store-unpinned'), 500);
        $import($f->mysql, ['dump_all' => true] + $from('store-webdav'));
        $import($f->sqlite, ['path' => 'missing/app.db'] + $from('store-sftp'), 422);
        $call->outside($room, [$xml('<d:resourcetype><d:collection/></d:resourcetype>')]);
        $import($f->database, $from('store-webdav'), 500);
        $call->outside($room, [['match' => 'PROPFIND ', 'status' => 403]]);
        $import($f->database, $from('store-webdav'), 500);
        $call->outside([...$room, ...$sftp(10737418241)]);
        $import($f->database, $from('store-sftp'), 422);
        $call->outside([['match' => 'df -Pk', 'stdout' => "x\n/dev/a 1 1 5"], ...$sftp()]);
        $import($f->database, $from('store-sftp'), 507);
        foreach (['docker run', 'rclone.conf'] as $step) {
            $call->outside([['match' => $step, 'exit_code' => 1, 'stderr' => 'failed'], ...$room, ...$sftp()]);
            $import($f->database, $from('store-sftp'), 422);
        }
        $call->outside($room);
        InstanceSettings::find(0)->update(['webhook_allow_localhost' => true, 'webhook_allowed_internal_hosts' => ['localhost']]);
        $port = FtpsServer::start(['directories' => ['/backups', '/backups/dumps'], 'files' => ['/backups/dumps/a b.sql.gz' => 4096]]);
        DB::table('s3_storages')->where('uuid', 'store-ftps')->update(['endpoint' => "ftps://localhost:$port/backups"]);
        $import($f->database, $from('store-ftps'));
        $import($f->database, ['path' => 'missing/a.sql'] + $from('store-ftps'), 422);
        $import($f->database, ['path' => 'dumps.sql'] + $from('store-ftps'), 422);

        // Uploads
        $body = ['source' => 'upload', 'upload_id' => $upload];
        $staged = fn (object $database, string $content): array => ["upload/imports/{$f->team->id}/$database->uuid/$upload/restore" => $content, "upload/imports/{$f->team->id}/$database->uuid/other/restore" => 'other'];
        $call->outside($room);
        $call->files($staged($f->mysql, 'SELECT 1;'));
        $import($f->database, $body, 422);
        $import($f->mysql, $body);
        $call->files($staged($f->sqlite, "SQLite format 3\0"));
        $import($f->sqlite, $body);
        $blocked = [
            '\\\\copy a from program', "-- from\nprogram",
            "x\n\\! id", '\\copy t from program \'id\'', 'a \\\\\\copy  x\\\\ program', '\\o | id', '\\gx |id', '\\setenv A b', "\\i\n", '\\e', '\\x `id`', "COPY t FROM PROGRAM 'id'", "copy t to/* a /* b */ c */program 'id'",
            "copy t from -- x\nprogram 'id'", "copy t from -- x\r  program", "select lo_import('/etc/passwd')", 'lo_export /* */ (', 'ALTER SYSTEM SET x = 1', "alter/**/system -- a\n reset all",
            "COPY t (a) FROM stdin;\nhow to program\n\\.\n\\! id\n", "/* x\nCOPY t FROM stdin;\n*/\nfrom program\n", "'\\'\nCOPY t FROM stdin;\nto program\n\\.\n", ":a\nCOPY t FROM stdin;\nto program\n\\.\n", "copy t from stdin;\nto program\n\\.\n",
            "\$a\$\nCOPY t FROM stdin;\nto program\n\\.\n\$a\$", "COPY t FROM stdin; -- x\nto program\n", "\xe9'\nCOPY t FROM stdin;\nto program\n\\.\n", "\\pset\nCOPY t FROM stdin;\nto program\n",
            gzencode('\\! id'), gzencode('SELECT 1;').gzencode("\n\\! id"), $zip(['a.sql' => '\\! id']), $zip(['a/' => '', 'a.sql' => gzencode('from program')]),
        ];
        $allowed = [
            'alter system -- x', '\\\\copy a from x', "-- from\n-- program",
            'SELECT 1;', '', 'how to pro\\gram', '\\\\! id', '\\copy a from stdin', 'toprogram', 'from progra', 'alter system', "alter system\nshow", 'lo_import x (', 'from /* program',
            "COPY t (a) FROM stdin;\nhow to program\n\\.\nSELECT 1;", "COPY t FROM stdin;\r\nx", "COPY t (a) FROM stdin;\n\\! id\nto program", "\\connect db\n\\restrict abc\nCOPY t FROM stdin;\nto program\n\\.\r\nSELECT 'it''s', a::text, \"copy\" /* a /* b */ c */;\nCOPY u FROM stdin;\nto program\n\\.\n",
            "\$a\$ \$b\$ \$a\$\nCOPY t FROM stdin;\nto program\n\\.\n", "SELECT '\\\\';\nCOPY t FROM stdin;\nto program\n\\.\n", 'PGDMP from program', "\xfd7zXZ\0\\! id", "PK\x03\x04 from program", "\x1f\x8b from program", $zip(['a' => '\\! id', 'b' => '']), 'BZh from program',
        ];
        foreach ([[$blocked, 422], [$allowed, 202]] as [$texts, $status]) {
            foreach ($texts as $text) {
                $call->files($staged($f->database, $text));
                $import($f->database, $body, $status);
            }
        }
        $call->files($staged($f->database, $zip(['a.sql' => 'SELECT 1;'])));
        $call->outside([['match' => 'df -Pk', 'stdout' => "x\n/dev/a 1 1 5"]]);
        $import($f->database, $body, 507);
        $call->outside([['match' => 'scp', 'exit_code' => 1, 'stderr' => 'lost'], ...$room]);
        $call->differs('ssh'); // An intended difference: Go also deletes the part of the file that can be on the server.
        $import($f->database, $body, 500);
        $call->files(null);

        // Another user, and Swarm
        $f->server->update(['user' => 'ubuntu']);
        $call->outside([...$file(' 42 5a 68 39 31 41')], $object());
        $import($f->database, ['replace_existing' => true] + $server);
        $import($f->mariadb, ['dump_all' => true] + $server);
        $import($f->database, $s3);
        $call->files($staged($f->database, 'SELECT 1;'));
        $import($f->database, $body);
        $call->files(null);
        $f->database->forceFill(['destination_type' => SwarmDocker::class, 'destination_id' => SwarmDocker::forceCreate(['uuid' => 'store-swarm', 'name' => 'swarm', 'network' => 'swarm', 'server_id' => $f->server->id])->id])->save();
        $import($f->database, $server, 501);
        expect(Cache::has('database-operation-pending:'.$f->database->uuid))->toBeFalse();
    },
];
