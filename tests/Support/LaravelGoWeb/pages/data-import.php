<?php

use App\Models\ServiceDatabase;
use App\Models\StandalonePostgresql;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

const DATA_IMPORT = '/resources/database-import';
const DATA_IMPORT_UPLOAD = '/upload/backup/postgres-shop';
const DATA_SERVER_FILE = ['source' => 'server', 'path' => '/srv/dump.sql', 'password' => LARAVEL_GO_WEB_PASSWORD];

/** A database of each kind of import and storages with files. Returns the IDs of the storages. */
function dataImports(string $status = 'running:healthy'): array
{
    dataRunning();
    $postgres = DB::table('standalone_postgresqls')->where('uuid', 'postgres-shop')->first();
    $place = ['destination_type' => $postgres->destination_type, 'destination_id' => $postgres->destination_id, 'environment_id' => $postgres->environment_id, 'status' => 'running:healthy', ...DATA_STAMPS];
    DB::table('standalone_postgresqls')->where('uuid', 'postgres-shop')->update(['status' => $status]);
    DB::table('standalone_sqlites')->insert(['uuid' => 'sqlite-shop', 'name' => 'sqlite', 'image' => 'peakimages/sqlite:3.53.4-v0.1.0', 'sqlite_databases' => 'main.db, main.db.old,../x,app', ...$place]);
    DB::table('standalone_redis')->insert(['uuid' => 'redis-shop', 'name' => 'redis', 'image' => 'redis:7.2', ...$place]);
    foreach (['mysql:8', 'mariadb:11', 'mongo:7', 'influxdb:2', 'cassandra:5', 'supabase/postgres:15', 'redis:7', 'clickhouse/clickhouse-server', 'nginx'] as $image) {
        $name = strtok(basename($image), ':');
        DB::table('service_databases')->insert(['uuid' => "import-$name", 'name' => $name, 'service_id' => dataId('service'), 'image' => $image, 'status' => 'running:healthy', ...DATA_STAMPS]);
    }
    DB::table('service_databases')->insert(['uuid' => 'import-custom', 'name' => 'custom', 'service_id' => dataId('service'), 'image' => 'nginx', 'custom_type' => 'mysql', 'status' => 'running:healthy', ...DATA_STAMPS]);
    DB::table('service_databases')->insert(['uuid' => 'import-compose', 'name' => 'compose', 'application_id' => dataId('application'), 'image' => 'postgres:17', 'status' => 'running:healthy', ...DATA_STAMPS]);

    return ['one' => dataStorage('one', ['endpoint' => 'http://93.184.216.34', 'description' => 'the <first>']), 'off' => dataStorage('off', ['name' => 'A off', 'is_usable' => false, 'endpoint' => 'http://93.184.216.34']),
        'bucket' => dataStorage('bucket', ['name' => 'B', 'bucket' => 'a..b']), 'foreign' => dataStorage('foreign', ['team_id' => 0]), 'none' => null, 'missing' => 999];
}

/** An intended difference: Go lists the S3 storages only for a user who can use the credentials of the team. */
function dataImportForm(LaravelGoWebBrowser $browser, string $path, bool $credentials): void
{
    $browser->get(DATA_IMPORT."/$path", DATA_JSON);
    $body = array_last($browser->log)['body'];
    if ($browser->runtime === 'php' && ! $credentials && isset($body->form)) {
        $body->form->storages = [];
    }
}

function dataImportFile(string $content = 'SELECT 1;'): string
{
    $path = getenv('LARAVEL_GO_WEB_DIR').'/storage/app/upload/'.dataTeam().'/postgres-shop/restore';
    is_dir(dirname($path)) || mkdir(dirname($path), 0777, true);
    file_put_contents($path, $content);

    return $path;
}

/** The answers of a server with a backup file. */
function dataImportRules(string $size = '4096', string $magic = ' 50 47 44 4d 50 01'): array
{
    return optionalReplies([['match' => 'stat -c', 'stdout' => $size], ['match' => 'od -An', 'stdout' => $magic], ['match' => 'docker info', 'stdout' => '/var/lib/docker'],
        ['match' => 'df -Pk', 'stdout' => "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/a 1 1 99999999 1% /"], ['match' => 'ls -l', 'stdout' => '-rw-r--r-- 1 root root 4096 dump.sql']]);
}

function dataImportUpload(LaravelGoWebBrowser $browser, ?string $content, array $fields = [], string $name = 'dump.sql', string $path = DATA_IMPORT_UPLOAD): LaravelGoWebReply
{
    $parts = array_map(fn (string $key, mixed $value): array => ['name' => $key, 'contents' => (string) $value], array_keys($fields), $fields);

    return dataUpload($browser, $path, $content === null ? $parts : [...$parts, ['name' => 'file', 'contents' => $content, 'filename' => $name]]);
}

/** The file for the next import, as a part of the comparison. */
function dataStagedFile(LaravelGoWebBrowser $browser): void
{
    $file = getenv('LARAVEL_GO_WEB_DIR').'/storage/app/upload/'.dataTeam().'/postgres-shop/restore';
    clearstatcache();
    $browser->log[] = ['staged' => is_file($file) ? md5_file($file) : null];
}

describe('the database import', function () {
    it('has the same form', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $browser->random(['command']);
            if ($user !== 'guest') {
                $browser->login($user);
            }
            dataImports();
            foreach (['database/postgres-shop', 'database/sqlite-shop', 'database/redis-shop', 'database/import-mysql', 'database/none', 'database/app-shop', 'service-database/postgres-shop',
                'service-database/import-mysql', 'service-database/import-redis', 'service-database/import-postgres', 'service-database/import-compose', 'service-database/none', 'service-database/part-sleeping'] as $path) {
                dataImportForm($browser, $path, ! in_array($user, ['member', 'granted'], true));
            }
        });
    })->with(['guest', 'root', 'owner', 'member', 'granted', 'undecided']);

    it('sends old links to the backups', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            if ($user !== 'guest') {
                $browser->login($user);
            }
            $service = '/project/project-shop/environment/env-production/service/service-shop';
            foreach (['/project/project-shop/environment/env-staging/database/postgres-shop/import-backup?a=b', "$service/import-backup", "$service/import-backup/import-mysql", "$service/import-mysql/import", '/project/none/environment/none/database/n%20o/import-backup'] as $path) {
                $browser->get($path);
                $browser->visit($path);
            }
            $browser->post("$service/import-backup");
        });
    })->with(['guest', 'owner', 'root']);

    it('has the same script for each engine', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            dataImports();
            DB::table('instance_settings')->update(['upload_s3_storage_id' => dataStorage('uploads', ['team_id' => 0])]);
            foreach (['service-database/import-mysql', 'service-database/import-mariadb', 'service-database/import-mongo', 'service-database/import-influxdb', 'service-database/import-cassandra', 'service-database/import-custom', 'service-database/import-nginx', 'service-database/import-clickhouse-server', 'database/sqlite-shop'] as $path) {
                $browser->get(DATA_IMPORT."/$path", DATA_JSON);
                foreach (['', '?dumpAll=1', '?dumpAll=1&restoreMysqlUsers=1', '?replaceExisting=1&keepOwners=1', '?sqliteDatabase=app', '?sqliteDatabase=other.db'] as $query) {
                    $browser->get(DATA_IMPORT."/$path/command$query", DATA_JSON);
                }
            }
            $browser->get(DATA_IMPORT.'/database/sqlite-shop/command?dumpAll=x&replaceExisting[]=1&sqliteDatabase[]=1', DATA_JSON);
            DB::table('standalone_sqlites')->update(['sqlite_databases' => ' ']);
            $browser->get(DATA_IMPORT.'/database/sqlite-shop', DATA_JSON);
            $browser->get(DATA_IMPORT.'/database/sqlite-shop/command', DATA_JSON);
        });
    });

    it('has the same form for a database that does not run', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            dataImports('exited:unhealthy');
            $browser->get(DATA_IMPORT.'/database/postgres-shop', DATA_JSON);
            $browser->outside(dataImportRules());
            dataPost($browser, DATA_IMPORT.'/database/postgres-shop/run', DATA_SERVER_FILE);
        });
    });

    it('checks a file on the server', function (string $user, array $form, string $database = 'database/postgres-shop', array $rules = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $database, $rules) {
            $browser->login($user);
            dataImports();
            dataImportFile();
            $browser->outside([...$rules, ...dataImportRules()]);
            dataPost($browser, DATA_IMPORT."/$database/check-file", $form);
            dataStagedFile($browser);
        });
    })->with([
        ['owner', ['path' => '/srv/dump.sql']], ['member', ['path' => '/srv/dump.sql']], ['root', ['path' => '/srv/dump.sql']], ['undecided', ['path' => '/srv/dump.sql']], ['granted', ['path' => '/srv/dump.sql']],
        ['granted', ['path' => '/data/coolify/backups/databases/bakery-1/shop-postgres-shop/a.dmp']], ['granted', ['path' => '/data/coolify/backups/databases/bakery-2/shop-postgres-shop/a.dmp']],
        ['granted', ['path' => '/data/coolify/backups/databases/bakery-1/shop-postgres-shop/x/a.dmp']], ['granted', ['path' => '/srv/dump.sql'], 'service-database/import-mysql'],
        ['owner', []], ['owner', ['path' => ' ']], ['owner', ['path' => ['a']]], ['owner', ['path' => '/'.str_repeat('a', 4096)]], ['owner', ['path' => 'dump.sql']], ['owner', ['path' => '/a/../b']], ['owner', ['path' => '/a;id']],
        ['owner', ['path' => '/ä']], ['owner', ['path' => '/a b.sql']], ['owner', ['path' => "/a'b"]], ['owner', ['path' => '/srv/sqlite-backup-app-1.db'], 'database/sqlite-shop'], ['owner', ['path' => '/srv/main.db.old.gz'], 'database/sqlite-shop'],
        ['owner', ['path' => '/srv/dump.sql'], 'service-database/import-mysql'], ['owner', ['path' => '/srv/dump.sql'], 'service-database/import-compose'],
        ['owner', ['path' => '/srv/none.sql'], 'database/postgres-shop', [['match' => 'ls -l', 'exit_code' => 2, 'stderr' => 'No such file']]],
        ['owner', ['path' => '/srv/lost.sql'], 'database/postgres-shop', [['match' => 'ls -l', 'exit_code' => 255, 'stderr' => 'Connection refused']]],
    ]);

    it('checks a file in a storage', function (string $user, string $storage, mixed $path, array $http = [], string $database = 'database/postgres-shop') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $storage, $path, $http, $database) {
            $browser->login($user);
            $ids = dataImports();
            $browser->outside([], [...$http, ...optionalReplies([['match' => 'HEAD ', 'status' => 200, 'headers' => ['Content-Length' => 1536]], ['match' => 'list-type=2', 'body' => '<?xml version="1.0"?><ListBucketResult><Name>bucket</Name></ListBucketResult>']])]);
            dataPost($browser, DATA_IMPORT."/$database/check-s3", ['storageId' => $ids[$storage], 'path' => $path]);
        });
    })->with([
        ['owner', 'one', 'dumps/a.sql'], ['owner', 'one', ' /dumps/a b+c=d@e.sql '], ['member', 'one', 'a.sql'], ['root', 'one', 'a.sql'], ['granted', 'one', 'a.sql'],
        ['granted', 'one', '/data/coolify/backups/databases/bakery-1/shop-postgres-shop/a.dmp'], ['owner', 'off', 'a.sql'], ['owner', 'bucket', 'a.sql'], ['owner', 'foreign', 'a.sql'], ['owner', 'missing', 'a.sql'], ['owner', 'none', 'a.sql'],
        ['owner', 'one', null], ['owner', 'one', ['a']], ['owner', 'one', '/'], ['owner', 'one', 'a/../b'], ['owner', 'one', 'a$b'], ['owner', 'one', 'a;b'], ['owner', 'one', 'sqlite-backup-app-1.db', [], 'database/sqlite-shop'],
        ['owner', 'one', 'none.sql', [['match' => 'HEAD ', 'status' => 404]]],
    ]);

    it('starts an import', function (string $user, array $form, string $database = 'database/postgres-shop', array $rules = [], bool $sudo = false) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $database, $rules, $sudo) {
            $browser->random(['operation_uuid', 'operationUuid']);
            $browser->login($user);
            $ids = dataImports();
            if ($sudo) {
                DB::table('servers')->where('team_id', dataTeam())->update(['user' => 'deploy']);
            }
            dataImportFile();
            $browser->outside([...$rules, ...dataImportRules()], optionalReplies([['match' => 'HEAD ', 'status' => 200, 'headers' => ['Content-Length' => 4096]]]));
            dataPost($browser, DATA_IMPORT."/$database/run", [...$form, ...(isset($form['storageId']) ? ['storageId' => $ids[$form['storageId']]] : [])]);
            dataStagedFile($browser);
        });
    })->with([
        'server file' => ['owner', DATA_SERVER_FILE], 'non-root user' => ['owner', DATA_SERVER_FILE, 'database/postgres-shop', [], true], 'options' => ['owner', ['dumpAll' => true, 'replaceExisting' => true, 'keepOwners' => true] + DATA_SERVER_FILE],
        'MySQL users' => ['owner', ['dumpAll' => true, 'restoreMysqlUsers' => true] + DATA_SERVER_FILE, 'service-database/import-mysql'], 'SQLite' => ['owner', ['sqliteDatabase' => 'app'] + DATA_SERVER_FILE, 'database/sqlite-shop'],
        'member' => ['member', DATA_SERVER_FILE], 'other team' => ['root', DATA_SERVER_FILE], 'undecided' => ['undecided', DATA_SERVER_FILE], 'granted' => ['granted', DATA_SERVER_FILE],
        'granted backup' => ['granted', ['path' => '/data/coolify/backups/databases/bakery-1/shop-postgres-shop/a.dmp'] + DATA_SERVER_FILE], 'granted service' => ['granted', DATA_SERVER_FILE, 'service-database/import-mysql'],
        'wrong password' => ['owner', ['password' => 'wrong'] + DATA_SERVER_FILE], 'no password' => ['owner', ['password' => null] + DATA_SERVER_FILE], 'no source' => ['owner', ['source' => null] + DATA_SERVER_FILE], 'unknown source' => ['owner', ['source' => 'ftp', 'storageId' => 'none', 'path' => ['a']] + DATA_SERVER_FILE],
        'no path' => ['owner', ['path' => ' '] + DATA_SERVER_FILE], 'relative path' => ['owner', ['path' => 'dump.sql'] + DATA_SERVER_FILE], 'unsafe path' => ['owner', ['path' => '/a/../b'] + DATA_SERVER_FILE], 'bad option' => ['owner', ['dumpAll' => 'x', 'keepOwners' => 'y'] + DATA_SERVER_FILE],
        'empty file' => ['owner', DATA_SERVER_FILE, 'database/postgres-shop', [['match' => 'stat -c', 'stdout' => '0']]], 'missing file' => ['owner', DATA_SERVER_FILE, 'database/postgres-shop', [['match' => 'stat -c', 'exit_code' => 1, 'stderr' => "stat: cannot statx '<b>'"]]],
        'no room' => ['owner', DATA_SERVER_FILE, 'database/postgres-shop', [['match' => 'df -Pk', 'stdout' => "Filesystem\n/dev/a 1 1 5 1% /"]]], 'compressed' => ['owner', DATA_SERVER_FILE, 'database/postgres-shop', [['match' => 'od -An', 'stdout' => ' 42 5a 68 39 31 41']]],
        'no engine' => ['owner', DATA_SERVER_FILE, 'service-database/import-nginx'], 'Redis' => ['owner', DATA_SERVER_FILE, 'database/redis-shop'], 'Compose application' => ['owner', DATA_SERVER_FILE, 'service-database/import-compose'],
        'storage' => ['owner', ['source' => 's3', 'storageId' => 'one', 'path' => 'dumps/a.sql'] + DATA_SERVER_FILE], 'storage without path' => ['owner', ['source' => 's3', 'storageId' => 'one', 'path' => null] + DATA_SERVER_FILE],
        'no storage' => ['owner', ['source' => 's3', 'storageId' => 'none'] + DATA_SERVER_FILE], 'foreign storage' => ['owner', ['source' => 's3', 'storageId' => 'foreign'] + DATA_SERVER_FILE], 'granted storage' => ['granted', ['source' => 's3', 'storageId' => 'one'] + DATA_SERVER_FILE],
        'upload without ID' => ['owner', ['source' => 's3-upload'] + DATA_SERVER_FILE], 'upload' => ['owner', ['source' => 'upload'] + DATA_SERVER_FILE], 'granted upload' => ['granted', ['source' => 'upload'] + DATA_SERVER_FILE],
        'upload of another database' => ['owner', ['source' => 'upload'] + DATA_SERVER_FILE, 'service-database/import-mysql'],
    ]);

    it('refuses an unsafe upload and a second import', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->random(['operation_uuid', 'operationUuid']);
            $browser->login();
            dataImports();
            $browser->outside(dataImportRules());
            dataImportFile("\\! id\nSELECT 1;");
            dataPost($browser, DATA_IMPORT.'/database/postgres-shop/run', ['source' => 'upload'] + DATA_SERVER_FILE);
            dataStagedFile($browser);
            dataPost($browser, DATA_IMPORT.'/database/postgres-shop/run', DATA_SERVER_FILE);
            dataPost($browser, DATA_IMPORT.'/database/postgres-shop/run', DATA_SERVER_FILE);
            DB::table('activity_log')->update(['properties' => json_encode(['status' => 'finished'])]);
            $lock = Cache::lock('database-import:postgres-shop', 600);
            $lock->get();
            dataImportFile();
            dataPost($browser, DATA_IMPORT.'/database/postgres-shop/run', DATA_SERVER_FILE);
            dataStagedFile($browser);
            $lock->release();
        });
    });

    it('selects the upload', function (string $user, string $database, mixed $name, bool $uploaded = true) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $database, $name, $uploaded) {
            $browser->login($user);
            dataImports();
            $uploaded && dataImportFile();
            dataPost($browser, DATA_IMPORT."/$database/select-upload", ['name' => $name]);
        });
    })->with([['owner', 'database/postgres-shop', 'a.sql'], ['owner', 'database/postgres-shop', 'a.sql', false], ['owner', 'database/postgres-shop', ['a']], ['owner', 'database/sqlite-shop', 'app.gz'], ['member', 'database/postgres-shop', 'a.sql'], ['granted', 'database/postgres-shop', null], ['undecided', 'database/postgres-shop', 'a.sql']]);

    it('shows the output of its imports only', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $browser->login($user);
            dataImports();
            $log = fn (string $type, int $id, string $lines, array $more = []): int => DB::table('activity_log')->insertGetId(['log_name' => 'default', 'description' => $lines, 'subject_type' => $type, 'subject_id' => $id, 'properties' => json_encode(['team_id' => dataTeam(), 'status' => 'finished', ...$more]), 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            $lines = json_encode([['order' => 2, 'output' => "b\n", 'type' => 'stdout'], ['order' => 1, 'output' => "ä <a>\n"], ['order' => 10, 'output' => 'c']]);
            $ids = [$log(StandalonePostgresql::class, dataId('database'), $lines, ['exitCode' => 0]), $log(StandalonePostgresql::class, dataId('database'), 'no JSON'), $log(StandalonePostgresql::class, 999, $lines), $log(ServiceDatabase::class, dataId('database'), $lines), 0, 99999];
            foreach ($ids as $id) {
                $browser->get(DATA_IMPORT."/database/postgres-shop/activity/$id", DATA_JSON);
            }
            $part = (int) DB::table('service_databases')->where('uuid', 'import-mysql')->value('id');
            $browser->get(DATA_IMPORT.'/service-database/import-mysql/activity/'.$log(ServiceDatabase::class, $part, $lines, ['exitCode' => 1]), DATA_JSON);
        });
    })->with(['owner', 'member', 'granted', 'root']);

    it('follows the team of the database', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->random(['command', 'operation_uuid', 'operationUuid']);
            dataImports();
            DB::table('team_user')->insertOrIgnore(['team_id' => 0, 'user_id' => DB::table('users')->where('email', 'owner@coolify.test')->value('id'), 'role' => 'member']);
            $browser->login();
            DB::table('projects')->where('uuid', 'project-shop')->update(['team_id' => 0]);
            dataImportForm($browser, 'database/postgres-shop', false);
            dataPost($browser, DATA_IMPORT.'/database/postgres-shop/run', DATA_SERVER_FILE);
            dataImportUpload($browser, 'SELECT 1;');
        });
    });
});

const DATA_S3_UPLOAD = DATA_IMPORT.'/database/postgres-shop/s3-upload';

/** Selects the storage of the instance for uploads, and answers as S3. */
function dataUploadStorage(LaravelGoWebBrowser $browser, array $http = [], array $ssh = []): void
{
    DB::table('instance_settings')->update(['upload_s3_storage_id' => dataStorage('uploads', ['team_id' => 0, 'endpoint' => 'http://93.184.216.34'])]);
    $browser->outside([...$ssh, ...dataImportRules()], [
        ...$http, ...optionalReplies([['match' => '?uploads', 'body' => '<?xml version="1.0"?><InitiateMultipartUploadResult><Bucket>b</Bucket><UploadId>multi/part+1</UploadId></InitiateMultipartUploadResult>'],
            ['match' => 'GET ', 'body' => '<?xml version="1.0"?><ListPartsResult><IsTruncated>false</IsTruncated><Part><PartNumber>1</PartNumber><ETag>"a&amp;1"</ETag><Size>1</Size></Part></ListPartsResult>'],
            ['match' => 'POST ', 'body' => '<?xml version="1.0"?><CompleteMultipartUploadResult><ETag>x</ETag></CompleteMultipartUploadResult>'],
            ['match' => 'HEAD ', 'status' => 200, 'headers' => ['Content-Length' => 4096]], ['match' => 'DELETE ', 'status' => 204]]),
    ]);
}

/** Starts an upload and returns its ID. The comparison has the URLs of the parts without the time. */
function dataStartUpload(LaravelGoWebBrowser $browser, array $form = [], string $path = DATA_S3_UPLOAD): ?string
{
    $body = json_decode(dataPost($browser, "$path/start", $form + ['filename' => 'dump.sql', 'size' => 4096])->body);
    $entry = json_decode(json_encode(array_pop($browser->log)));
    foreach ($entry->body->parts ?? [] as $part) {
        $part->url = preg_replace('/(X-Amz-(?:Date|Signature)=)[^&]+/', '$1<time>', $part->url);
    }
    $browser->log[] = $entry;

    return $body->uploadId ?? null;
}

/** The markers of the uploads, as a part of the comparison. */
function dataMarkers(LaravelGoWebBrowser $browser): void
{
    $files = glob(getenv('LARAVEL_GO_WEB_DIR').'/storage/app/upload/s3-imports/*/*.json');
    $browser->log[] = ['markers' => array_map(fn (string $file): array => [basename($file, '.json'), json_decode(file_get_contents($file), true)], $files)];
}

describe('the upload to the storage of the instance', function () {
    it('starts, completes and imports', function (string $user, string $database = 'database/postgres-shop', bool $sudo = false) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $database, $sudo) {
            $browser->random(['uploadId', 'operation_uuid', 'operationUuid']);
            dataImports();
            $sudo && DB::table('servers')->update(['user' => 'deploy']);
            dataImportFile();
            $browser->login($user);
            dataUploadStorage($browser);
            $path = DATA_IMPORT."/$database";
            $id = dataStartUpload($browser, [], "$path/s3-upload");
            dataMarkers($browser);
            $run = ['source' => 's3-upload', 'uploadId' => $id ?? 'none', 'password' => LARAVEL_GO_WEB_PASSWORD];
            dataPost($browser, "$path/run", $run);
            dataPost($browser, "$path/s3-upload/complete", ['uploadId' => $id]);
            dataMarkers($browser);
            dataStagedFile($browser);
            dataPost($browser, "$path/run", ['password' => 'x'] + $run);
            dataPost($browser, "$path/run", $run);
        });
    })->with([['owner'], ['owner', 'service-database/import-mysql', true], ['owner', 'database/sqlite-shop'], ['member'], ['granted'], ['undecided'], ['root'], ['granted', 'service-database/import-mysql']]);

    it('refuses other files', function (array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form) {
            $browser->random(['uploadId']);
            dataImports();
            $browser->login();
            dataUploadStorage($browser);
            dataStartUpload($browser, $form);
            dataMarkers($browser);
        });
    })->with([[['filename' => null]], [['filename' => ['a']]], [['size' => 0]], [['size' => -1]], [['size' => 'x']], [['size' => 10 * 1024 ** 3]], [['size' => 10 * 1024 ** 3 + 1]], [['filename' => 'a.exe']], [['filename' => 'a.php.sql']], [['filename' => '.sql']],
        [['filename' => '../../ä b..$(id)/Dümp  1..sql.GZ']], [['filename' => str_repeat('a', 200).'.sql']], [['filename' => '--.sql/']], [['size' => 64 * 1024 ** 2 + 1, 'previousUploadId' => 'x']]]);

    it('has a limit and removes the last upload', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->random(['uploadId']);
            dataImports();
            $browser->login();
            dataStartUpload($browser);
            dataUploadStorage($browser);
            $id = null;
            foreach (range(1, 7) as $i) {
                $id = dataStartUpload($browser, $i === 3 ? ['previousUploadId' => $id] : []) ?? $id;
            }
            foreach ([$id, $id, null, 'x', ['a']] as $upload) {
                dataPost($browser, DATA_S3_UPLOAD.'/abort', ['uploadId' => $upload]);
            }
            // The upload belongs to one database.
            $other = dataStartUpload($browser);
            foreach (['abort', 'complete'] as $action) {
                dataPost($browser, DATA_IMPORT."/database/sqlite-shop/s3-upload/$action", ['uploadId' => $other]);
            }
            dataPost($browser, DATA_IMPORT.'/database/sqlite-shop/run', ['source' => 's3-upload', 'uploadId' => $other, 'password' => LARAVEL_GO_WEB_PASSWORD]);
            $browser->log[] = ['count' => count(glob(getenv('LARAVEL_GO_WEB_DIR').'/storage/app/upload/s3-imports/*/*.json'))];
        });
    });

    it('handles a failure of the storage', function (array $http, int $size = 4096) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($http, $size) {
            $browser->random(['uploadId']);
            dataImports();
            $browser->login();
            dataUploadStorage($browser, $http);
            $id = dataStartUpload($browser, ['size' => $size]);
            dataPost($browser, DATA_S3_UPLOAD.'/complete', ['uploadId' => $id]);
            dataPost($browser, DATA_S3_UPLOAD.'/complete', ['uploadId' => $id]);
            dataMarkers($browser);
        });
    })->with([
        'other size' => [[], 4097], 'missing part' => [[], 64 * 1024 ** 2 + 1], 'no start' => [[['match' => '?uploads', 'status' => 403, 'body' => '<Error><Code>AccessDenied</Code><Message>No <![CDATA[<b>]]></Message></Error>']]],
        'no list' => [[['match' => 'GET ', 'status' => 404, 'body' => '<Error><Code>NoSuchUpload</Code><Message>gone</Message></Error>']]], 'no delete' => [[['match' => 'DELETE ', 'status' => 403, 'body' => '<Error><Code>AccessDenied</Code><Message>no</Message></Error>']], 4097],
        'pages' => [[['match' => 'part-number-marker=1', 'body' => '<ListPartsResult><IsTruncated>false</IsTruncated><Part><PartNumber>2</PartNumber><ETag>"2"</ETag></Part></ListPartsResult>'],
            ['match' => 'GET ', 'body' => '<ListPartsResult><IsTruncated>true</IsTruncated><NextPartNumberMarker>1</NextPartNumberMarker><Part><PartNumber>1</PartNumber><ETag>"1"</ETag></Part></ListPartsResult>'], ['match' => 'HEAD ', 'status' => 200, 'headers' => ['Content-Length' => 64 * 1024 ** 2 + 1]]], 64 * 1024 ** 2 + 1],
    ]);
});

describe('the backup upload', function () {
    it('takes a file', function (string $user, ?string $content, array $fields = [], string $name = 'dump.sql', string $path = DATA_IMPORT_UPLOAD) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $content, $fields, $name, $path) {
            $browser->login($user);
            dataImports();
            dataImportUpload($browser, $content, $fields, $name, $path);
            dataStagedFile($browser);
        });
    })->with([
        ['owner', 'SELECT 1;'], ['member', 'SELECT 1;'], ['granted', 'SELECT 1;'], ['root', 'SELECT 1;'], ['undecided', 'SELECT 1;'], ['owner', null], ['owner', "\0", [], 'dump.sql'], ['owner', 'x', [], 'dump.exe'], ['owner', 'x', [], 'a.php.sql'], ['owner', 'x', [], '../.sql'],
        ['owner', gzencode('x', 9), [], 'A.SQL.GZ'], ['owner', 'SELECT 1;', ['dztotalfilesize' => 4]], ['owner', 'SELECT 1;', ['dztotalfilesize' => 10 * 1024 ** 3 + 1]], ['owner', 'SELECT 1;', ['dztotalchunkcount' => 2, 'dzchunkindex' => 0, 'dzuuid' => 'one']],
        ['owner', 'SELECT 1;', ['dztotalchunkcount' => 1, 'dzchunkindex' => 0, 'dzuuid' => 'one', 'dztotalfilesize' => 9]], ['owner', 'SELECT 1;', [], 'dump.sql', '/upload/backup/none'], ['owner', 'SELECT 1;', [], 'dump.sql', '/upload/backup/import-mysql'],
        ['granted', 'SELECT 1;', [], 'dump.sql', '/upload/backup/import-mysql'], ['owner', 'SELECT 1;', [], 'dump.sql', '/upload/backup/import-compose'],
    ]);

    it('joins the chunks', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            dataImports();
            $chunks = array_map(fn (int $i): string => "SELECT $i;\n", range(0, 11));
            $fields = ['dzuuid' => 'Up/load\\'.str_repeat('é', 30), 'dztotalchunkcount' => 12, 'dztotalfilesize' => strlen(implode('', $chunks))];
            foreach ([3, 11, 0, 10, 1, 2, 4, 4, 5, 6, 7, 8, 9] as $index) {
                // The next chunk can go to the other runtime.
                dataImportUpload($browser, $chunks[$index], ['dzchunkindex' => $index] + $fields);
                dataStagedFile($browser);
            }
            dataImportUpload($browser, 'SELECT 12345;', ['dzchunkindex' => 0, 'dzuuid' => 'b', 'dztotalfilesize' => 20, 'dztotalchunkcount' => 2]);
            dataImportUpload($browser, 'SELECT 12345;', ['dzchunkindex' => 1, 'dzuuid' => 'b', 'dztotalfilesize' => 20, 'dztotalchunkcount' => 2]);
        });
    });

    it('uses the storage of the instance', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            dataImports();
            DB::table('instance_settings')->update(['upload_s3_storage_id' => dataStorage('uploads', ['team_id' => 0])]);
            dataImportUpload($browser, 'SELECT 1;');
        });
    });
});
