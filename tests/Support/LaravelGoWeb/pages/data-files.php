<?php

use App\Enums\BackupStorageType;
use GuzzleHttp\Client;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

const DATA_LISTING = "directory\t4096\t1767225600\t755\troot\troot\t./etc\nregular file\t1536\t1767225601\t644\tapp\tapp\t./B file.yml\n"
    ."regular file\t0\t0\t600\tapp\tapp\t./a<b>.env\nsymbolic link\t11\t1767225602\t777\troot\troot\t./current\nregular file\t12\t1767225603\t644\n";

/** Marks the resources and the parts of the service as running. */
function dataRunning(bool $key = true): void
{
    if ($key) {
        dataKey();
    }
    foreach (DATA_MODELS as [$table, $uuid]) {
        if ($table !== 'services') {
            DB::table($table)->where('uuid', $uuid)->update(['status' => 'running:healthy']);
        }
    }
    foreach (['service_applications' => ['web', 'old; reboot'], 'service_databases' => ['db', 'sleeping']] as $table => $names) {
        foreach ($names as $name) {
            DB::table($table)->insert(['uuid' => "part-$name", 'name' => $name, 'service_id' => dataId('service'), 'image' => 'nginx', 'status' => $name === 'sleeping' ? 'exited' : 'running:healthy', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
        }
    }
}

/** As dataRunning(), and the application and the service as a whole are running too. Only the part `sleeping` is not. */
function dataFilesRunning(bool $key = true): void
{
    dataRunning($key);
    DB::table('additional_destinations')->delete();
    DB::table('service_databases')->where('uuid', 'part-sleeping')->update(['exclude_from_status' => true]);
}

/** PHP lists these rows without an order. This gives the order of their IDs until the next update. */
function dataInOrder(): void
{
    foreach (['service_databases', 'scheduled_database_backups'] as $table) {
        DB::statement("CLUSTER $table USING {$table}_pkey");
    }
}

function dataContainer(string $type): string
{
    return ['application' => 'app-shop-1', 'service' => 'web-service-shop', 'database' => 'postgres-shop'][$type];
}

/** @return list<array<string, mixed>> */
function dataContainerRules(array $rules = []): array
{
    $row = fn (string $name, string $state, string $labels = ''): string => json_encode(['ID' => $name, 'Names' => $name, 'State' => $state, 'Labels' => $labels])."\n";

    return [
        ...$rules,
        ...optionalReplies([['match' => 'docker ps', 'stdout' => $row('app-shop-1', 'running').$row('app-shop-2', 'exited').$row('app-shop-pr-3', 'running', 'coolify.pullRequestId=3')],
            ['match' => 'WorkingDir', 'stdout' => "/app\n"],
            ['match' => 'find .', 'stdout' => DATA_LISTING]]),
    ];
}

/** Sends an upload as the browser does. */
function dataUpload(LaravelGoWebBrowser $browser, string $path, array $parts): LaravelGoWebReply
{
    $response = (new Client)->request('POST', 'http://127.0.0.1:'.$browser->lab->port($browser->runtime).$path, [
        'http_errors' => false, 'allow_redirects' => false, 'timeout' => 20, 'multipart' => $parts,
        'headers' => ['Host' => LaravelGoWebLab::HOST, 'Accept' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest', 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']),
            'Cookie' => implode('; ', array_map(fn (string $name, string $value): string => "$name=$value", array_keys($browser->cookies), $browser->cookies))],
    ]);

    return new LaravelGoWebReply($browser, $response);
}

/** Opens a download link and adds the file to the comparison. */
function dataDownload(LaravelGoWebBrowser $browser, string $path, array $headers = ['Content-Disposition', 'Content-Length', 'X-Accel-Buffering', 'Content-Type']): LaravelGoWebReply
{
    $reply = $browser->get($path);
    // The web server of PHP leaves out the length of other answers.
    $file = str_starts_with((string) $reply->header('Content-Disposition'), 'attachment');
    $browser->log[] = ['file' => $file ? $reply->body : null, 'headers' => array_map(fn (string $name): ?string => $name === 'Content-Length' && ! $file ? null : $reply->header($name), $headers)];

    return $reply;
}

describe('the file browser', function () {
    it('shows the page', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            $browser->login($user);
            $browser->get(DATA_PATHS[$type].'/files?ui=svelte');
            dataFilesRunning();
            $browser->visit(DATA_PATHS[$type].'/files');
        });
    })->with(['owner', 'member', 'granted', 'undecided'])->with(['application', 'service', 'database']);

    it('opens the first folder', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            $browser->login($user)->status;
            dataPost($browser, DATA_PATHS[$type].'/files/load');
            dataFilesRunning();
            $browser->outside(dataContainerRules());
            dataPost($browser, DATA_PATHS[$type].'/files/load');
            $browser->outside(dataContainerRules([['match' => 'find .', 'stderr' => 'sh: not found', 'exit_code' => 127, 'optional' => true]]));
            dataPost($browser, DATA_PATHS[$type].'/files/load');
            $browser->outside(optionalReplies([['match' => 'docker ps', 'stderr' => 'Cannot connect <to> the Docker daemon', 'exit_code' => 1], ['match' => 'WorkingDir', 'exit_code' => 1]]));
            dataPost($browser, DATA_PATHS[$type].'/files/load');
        });
    })->with(['owner', 'granted', 'undecided'])->with(['application', 'service', 'database']);

    it('refuses a request without a login or a token', function (string $action) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action) {
            dataFilesRunning();
            dataPost($browser, DATA_PATHS['application']."/files/$action", ['name' => 'x']);
            $browser->login('owner');
            $browser->cookies['XSRF-TOKEN-HTTP'] = 'x';
            dataPost($browser, DATA_PATHS['application']."/files/$action", ['name' => 'x']);
        });
    })->with(['load', 'delete', 'download']);

    it('changes files', function (string $type, string $host) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $host) {
            dataFilesRunning();
            DB::table('servers')->update(['user' => $host]);
            $browser->login('owner');
            $browser->outside(dataContainerRules());
            $at = ['container' => dataContainer($type), 'path' => '/app/', 'useHelper' => false];
            $files = DATA_PATHS[$type].'/files';
            dataPost($browser, "$files/list", $at);
            dataPost($browser, "$files/list", ['name' => 'etc'] + $at);
            dataPost($browser, "$files/list", ['path' => null] + $at);
            dataPost($browser, "$files/create", ['name' => "it's new", 'kind' => 'directory'] + $at);
            dataPost($browser, "$files/create", ['name' => 'empty.txt', 'kind' => 'file'] + $at);
            dataPost($browser, "$files/chmod", ['name' => 'a.env', 'mode' => '0640'] + $at);
            dataPost($browser, "$files/chmod", ['name' => 'a.env', 'mode' => 'u+s'] + $at);
            dataPost($browser, "$files/rename", ['name' => 'a.env', 'newName' => '-rf'] + $at);
            dataPost($browser, "$files/write", ['name' => 'a.env', 'content' => "A=1\nB='two' \$x"] + $at);
            dataPost($browser, "$files/write", ['name' => 'empty', 'content' => null] + $at);
            dataPost($browser, "$files/delete", ['name' => 'a.env'] + $at);
            dataPost($browser, "$files/delete", ['name' => 'a.env', 'path' => '/'] + $at);
        });
    })->with(['application', 'service', 'database'])->with(['root', 'deploy']);

    it('needs the key of the server', function (string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type) {
            dataFilesRunning(false);
            $browser->login('owner');
            $at = ['container' => dataContainer($type), 'path' => '/app/', 'useHelper' => false, 'name' => 'x', 'kind' => 'file'];
            foreach (['load', 'list', 'create', 'read', 'delete', 'download'] as $action) {
                dataPost($browser, DATA_PATHS[$type]."/files/$action", $at);
            }
        });
    })->with(['application', 'service', 'database']);

    it('refuses names and paths that leave the folder', function (array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form) {
            dataFilesRunning();
            $browser->login('owner');
            $browser->outside(dataContainerRules());
            $files = DATA_PATHS['service'].'/files';
            $form += ['container' => 'web-service-shop', 'path' => '/app', 'useHelper' => false, 'name' => 'x', 'newName' => 'y', 'kind' => 'file', 'mode' => '644', 'content' => 'x'];
            foreach (['list', 'create', 'chmod', 'rename', 'read', 'write', 'delete', 'download'] as $action) {
                dataPost($browser, "$files/$action", $form);
            }
        });
    })->with([
        'parent' => [['name' => '..']], 'slash' => [['name' => 'a/../../etc']], 'backslash' => [['name' => 'a\\b']], 'zero' => [['name' => '0']], 'new name' => [['newName' => '../y']],
        'command' => [['name' => 'a$(id)']], 'pipe' => [['path' => '/app|id']], 'null byte' => [['path' => "/a\0b"]], 'relative' => [['path' => 'app']], 'dots' => [['path' => '/app/../etc']],
        'long' => [['name' => str_repeat('x', 256), 'path' => '/'.str_repeat('x', 4096)]], 'types' => [['name' => ['x'], 'path' => 5, 'useHelper' => 'maybe', 'container' => 7]],
        'empty' => [['name' => '', 'path' => '', 'container' => '', 'newName' => ' ', 'mode' => '', 'kind' => 'link']],
        'foreign container' => [['container' => 'postgres-shop']], 'stopped container' => [['container' => 'sleeping-service-shop']], 'unsafe container' => [['container' => 'old; reboot-service-shop']],
    ]);

    it('reads a file', function (string $answer, string $name, int $code = 0) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($answer, $name, $code) {
            dataFilesRunning();
            $browser->login('owner');
            $browser->outside(dataContainerRules([['match' => 'base64 --', 'stdout' => $answer, 'exit_code' => $code]]));
            dataPost($browser, DATA_PATHS['service'].'/files/read', ['container' => 'web-service-shop', 'path' => '/', 'useHelper' => false, 'name' => $name]);
        });
    })->with([
        'text' => ["OK\n".base64_encode("<b>A=1</b>\nÄ\n"), '.env.local'], 'empty' => ["OK\n", 'Dockerfile'], 'binary' => ["BINARY\n", 'x'], 'large' => ["TOOBIG\n", 'x'],
        'null byte' => ["OK\n".base64_encode("a\0b"), 'x.php'], 'not UTF-8' => ["OK\n".base64_encode("caf\xe9"), 'x.txt'], 'failure' => ['', 'x', 1], 'nonsense' => ["OK\n%%%", 'x'],
    ]);

    it('works through the helper container', function (string $status, string $host) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($status, $host) {
            $browser->random(['redirect']);
            dataFilesRunning();
            DB::table('servers')->update(['user' => $host]);
            $browser->login('owner');
            $browser->outside(dataContainerRules([['match' => 'State.Pid', 'stdout' => $status], ...optionalReplies([['match' => 'base64 --', 'stdout' => "OK\n".base64_encode('A=1')], ['match' => 'if [ -d', 'stdout' => 'file 100']])]));
            $at = ['container' => 'web-service-shop', 'path' => '/app', 'useHelper' => true];
            foreach (['etc', 'current', 'a<b>.env'] as $name) {
                foreach (['list', 'read', 'download'] as $action) {
                    dataPost($browser, DATA_PATHS['service']."/files/$action", ['name' => $name] + $at);
                }
            }
            dataPost($browser, DATA_PATHS['service'].'/files/delete', ['name' => 'etc'] + $at);
        });
    })->with([
        'user' => ["Uid:\t1000\t1001\t1001\t1001\nGid:\t1000\t1002\t1002\t1002\nGroups:\t10 20 \nCapPrm:\t00000000a80425fb\n"],
        'nonsense' => ["Uid:\tx\n"],
    ])->with(['root', 'deploy']);

    it('reports a helper image that the server cannot pull', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            dataFilesRunning();
            $browser->login('owner');
            $browser->outside(dataContainerRules([
                ['match' => 'State.Pid', 'stdout' => "Uid:\t0\t0\t0\t0\nGid:\t0\t0\t0\t0\nCapPrm:\t0\n"], ['match' => 'docker run', 'stderr' => "Unable to find image 'x' locally", 'exit_code' => 125], ['match' => 'find .', 'exit_code' => 126],
            ]));
            dataPost($browser, DATA_PATHS['service'].'/files/list', ['container' => 'web-service-shop', 'path' => '/app']);
        });
    });

    it('uploads a file', function (?string $name, string $host = 'root', array $fields = [], string $staged = '/tmp/coolify-upload-abcDEF1234') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($name, $host, $fields, $staged) {
            dataFilesRunning();
            DB::table('servers')->update(['user' => $host]);
            $browser->login('owner');
            $browser->outside(dataContainerRules([['match' => 'mktemp', 'stdout' => $staged]]));
            $parts = $name === null ? [] : [['name' => 'upload', 'contents' => 'text of the file', 'filename' => $name]];
            foreach ($fields + ['container' => 'web-service-shop', 'path' => '/app', 'useHelper' => '0'] as $field => $value) {
                $parts[] = ['name' => $field, 'contents' => $value];
            }
            dataUpload($browser, DATA_PATHS['service'].'/files/upload', $parts);
        });
    })->with([
        'file' => ['notes.txt'], 'non-root' => ["it's.txt", 'deploy'], 'parent' => ['../../etc/passwd'], 'windows' => ['C:\\dir\\a.txt'], 'command' => ['a;reboot.txt'], 'none' => [null],
        'text' => [null, 'root', ['upload' => 'x']], 'folder' => ['a.txt', 'root', ['path' => 'app']], 'wrong staging folder' => ['a.txt', 'root', [], '/etc'],
    ]);

    it('downloads with a link that works once', function (string $kind, string $name, string $host) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($kind, $name, $host) {
            $browser->random(['redirect']);
            dataFilesRunning();
            DB::table('servers')->update(['user' => $host]);
            $browser->login('owner');
            $browser->outside(dataContainerRules([['match' => 'if [ -d', 'stdout' => $kind], ...optionalReplies([['match' => 'cat --', 'stdout' => "\0binär"], ['match' => 'tar czf', 'stdout' => 'an archive']])]));
            $link = json_decode(dataPost($browser, DATA_PATHS['application'].'/files/download', ['container' => 'app-shop-1', 'path' => '/app', 'name' => $name])->body, true)['redirect'] ?? null;
            if ($link === null) {
                return;
            }
            $path = parse_url($link, PHP_URL_PATH);
            $other = new LaravelGoWebBrowser($browser->lab, $browser->runtime);
            $other->login('root');
            $browser->log[] = $other->get($path)->status;
            dataDownload($browser, $path);
            $path = parse_url(json_decode(dataPost($browser, DATA_PATHS['application'].'/files/download', ['container' => 'app-shop-1', 'path' => '/app', 'name' => $name])->body, true)['redirect'], PHP_URL_PATH);
            dataDownload($browser, $path);
            dataDownload($browser, $path);
        });
    })->with(['file' => ['file 100'], 'folder' => ['dir 100'], 'large' => ['file 1073741825'], 'pipe' => ['']])->with(['a "b" ü%.txt', 'plain.txt'])->with(['root', 'deploy']);

    it('sends large downloads through S3', function (bool $usable, string $size) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($usable, $size) {
            $browser->random(['pending', 'downloadId', 'redirect']);
            dataFilesRunning();
            $storage = DB::table('s3_storages')->insertGetId(['uuid' => 'storage-files', 'name' => 'Files', 'team_id' => 0, 'type' => BackupStorageType::S3->value, 'is_usable' => $usable, 'region' => 'us-east-1', 'bucket' => 'files', 'endpoint' => 'https://s3.example.com', 'key' => Crypt::encryptString('key'), 'secret' => Crypt::encryptString('secret'), 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            DB::table('instance_settings')->where('id', 0)->update(['file_download_s3_storage_id' => $storage]);
            $browser->login('owner');
            $browser->outside(dataContainerRules([['match' => 'if [ -d', 'stdout' => $size]]));
            foreach (range(1, 4) as $ignored) {
                dataPost($browser, DATA_PATHS['application'].'/files/download', ['container' => 'app-shop-1', 'path' => '/app', 'name' => 'a.txt']);
            }
        });
    })->with([[true, 'dir 100'], [true, 'file 5368709121'], [false, 'file 100']]);

    it('reports finished S3 downloads', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $owner = DB::table('users')->where('email', 'owner@coolify.test')->value('id');
            $ids = array_map(fn (int $n): string => "0198a7c4-0000-7000-8000-00000000000$n", range(1, 4));
            foreach ([['user_id' => $owner, 'status' => 'ready', 'url' => 'https://s3.example.com/x'], ['user_id' => $owner, 'status' => 'failed', 'message' => 'It failed.'], ['user_id' => 0, 'status' => 'ready', 'url' => 'https://s3.example.com/secret']] as $i => $result) {
                $browser->lab->redis()->set("pilot_cache_file-browser-s3-download:$ids[$i]", serialize($result));
            }
            $browser->login('owner');
            $path = DATA_PATHS['application'].'/files/downloads';
            dataPost($browser, $path, ['ids' => $ids]);
            dataPost($browser, $path, ['ids' => $ids]);
            dataPost($browser, $path, ['ids' => ['x']]);
            dataPost($browser, $path, ['ids' => 'x']);
            dataPost($browser, $path);
        });
    });
});
