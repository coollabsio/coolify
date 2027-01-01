<?php

use App\Models\Application;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\StandaloneDocker;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Storage;
use Tests\Support\LaravelGoWrites\Support\Calls;

$entry = function (string $name, string $content = '', string $type = '0', array $more = []): string {
    $header = str_pad($name, 100, "\0").sprintf("%07o\0%07o\0%07o\0", 0644, 0, 0).($more['size'] ?? sprintf("%011o\0", strlen($content))).sprintf("%011o\0", 0)
        .'        '.$type.str_repeat("\0", 100).($more['magic'] ?? "ustar\00000").str_repeat("\0", 80).str_pad($more['prefix'] ?? '', 167, "\0");
    $sum = array_sum(unpack($more['sum'] ?? 'C*', $header));

    return substr_replace($header, sprintf("%06o\0 ", $sum), 148, 8).$content.str_repeat("\0", (512 - strlen($content) % 512) % 512);
};
$end = str_repeat("\0", 1024);
$pax = function (string $key, string $value): string {
    $rest = " $key=$value\n";
    $length = strlen($rest) + 2;

    return (strlen((string) $length) + strlen($rest) === $length ? $length : $length + 1).$rest;
};
$form = function (array $fields, ?string $file = null): array {
    $body = '';
    foreach ($fields as $name => $value) {
        $body .= "--limit\r\nContent-Disposition: form-data; name=\"$name\"\r\n\r\n$value\r\n";
    }
    if ($file !== null) {
        $body .= "--limit\r\nContent-Disposition: form-data; name=\"file\"; filename=\"site.tar\"\r\nContent-Type: application/x-tar\r\n\r\n$file\r\n";
    }

    return [$body.'--limit--', ['Content-Type' => 'multipart/form-data; boundary=limit']];
};

// POST /applications/archive, /applications/archive/uploads, /applications/archive/uploads/s3 and /applications/{uuid}/archive
return [
    'fixtures' => function (object $f): void {
        GithubApp::forceCreate(['id' => 0, 'uuid' => 'public-github', 'name' => 'Public GitHub', 'team_id' => 0, 'is_public' => true, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
        $server = function (string $name, array $settings = []) use ($f): Server {
            $server = Server::factory()->create(['uuid' => "store-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => '10.0.1.'.(10 + Server::query()->count())]);
            $server->settings->update(['is_reachable' => true, 'is_usable' => true] + $settings);

            return $server;
        };
        $server('build', ['server_role' => 'build']);
        $server('empty')->standaloneDockers()->delete();
        StandaloneDocker::forceCreate(['uuid' => 'store-second', 'name' => 'second', 'network' => 'second', 'server_id' => $server('two')->id]);
        Application::factory()->create($f->location + ['uuid' => 'store-taken', 'name' => 'taken', 'fqdn' => 'https://taken.example.com']);
        foreach (['site' => $f, 'other-site' => $f->other] as $name => $side) {
            Application::factory()->create($side->location + ['uuid' => "store-$name", 'name' => $name, 'build_pack' => 'static', 'fqdn' => "https://$name.example.com"])->forceFill(['is_archive_source' => true])->saveQuietly();
        }
        $f->uploads = S3Storage::withoutEvents(fn () => S3Storage::forceCreate(['uuid' => 'uploads', 'name' => 'uploads', 'region' => 'eu', 'key' => 'k', 'secret' => 's', 'bucket' => 'bucket', 'endpoint' => 'http://s3.example.com', 'team_id' => 0, 'is_usable' => true]));
    },
    'run' => function (object $f, Calls $call) use ($entry, $end, $pax, $form): void {
        $call->random(['manual_webhook_secret_github', 'manual_webhook_secret_gitlab', 'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea']);
        $id = '5f0c1a52-3f0f-4d5e-8a0e-0123456789ab';
        $staged = fn (string $upload) => "upload/static-archives/{$f->team->id}/$upload";
        $site = $entry('dist/', type: '5').$entry('dist/index.html', '<h1>Hi</h1>').$end;
        $call->files(['upload/keep' => 'x']);

        // Uploads
        $uploads = '/api/v1/applications/archive/uploads';
        $upload = fn (array $fields, ?string $file, int $status, string $role = 'root') => $call('POST', $uploads, $form($fields, $file)[0], $status, $role, $form([])[1]);
        foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'granted' => 403, 'write' => 201] as $role => $status) {
            $upload(['upload_id' => $id], $site, $status, $role);
        }
        foreach (['store-site' => ['root' => 201, 'write' => 201, 'granted' => 201, 'member' => 403], 'store-other-site' => ['root' => 404], 'store-taken' => ['root' => 404]] as $app => $roles) {
            foreach ($roles as $role => $status) {
                $upload(['upload_id' => $id, 'application_uuid' => $app], $site, $status, $role);
            }
        }
        $call('POST', $uploads, ['upload_id' => 'x', 'file' => 'x'], 422);
        $upload([], null, 422);
        $upload(['dzuuid' => 'x'], $site, 422);
        $upload(['dzuuid' => strtoupper($id)], $site, 201);
        $upload(['upload_id' => $id, 'dztotalfilesize' => 1024 ** 3 + 1], $site, 422);
        $upload(['upload_id' => $id, 'dztotalchunkcount' => 2, 'dzchunkindex' => 0], $site, 200);
        $upload(['upload_id' => $id, 'dztotalchunkcount' => 3, 'dzchunkindex' => 2], $site, 200);
        $upload(['upload_id' => $id, 'dztotalchunkcount' => 1, 'dzchunkindex' => 0], $site, 201);
        $call->mayLog('uploads');
        $upload(['upload_id' => $id, 'dztotalchunkcount' => 0, 'dzchunkindex' => 0], $site, 500);
        $call->mayLog();

        // Archives
        $file = $entry('a.html', 'a');
        $octal = sprintf("%011o\0", 1);
        $good = [
            $file, $file.$end, gzencode($file.$end), gzencode($file).gzencode($entry('b.html', 'b').$end), gzencode($file.$end).'garbage', gzencode($file)."\x1f\x8b\x09", $entry('./').$entry('./a', 'x').$end,
            $entry('./dist/', type: '5').$entry('./dist/a', 'x').$end, $entry('dist/a', 'x').$entry('__MACOSX/a', 'x').$entry('.DS_Store', 'x').$end, $entry('a', 'x').$entry('b/c', 'x').$end,
            $entry('x', 'long/name.html', 'L').$file.$end, $entry('x', $pax('path', 'long/pax.html').$pax('mtime', '1.5'), 'x').$file.$end, $entry('x', $pax('comment', 'x'), 'g').$file.$end,
            $entry('a', 'x', '7').$end, $entry('a', 'x', "\0").$end, $entry('a', 'x', more: ['prefix' => 'deep/down']).$end, $entry('a', 'x', more: ['magic' => 'ustar  0', 'prefix' => 'deep/down']).$end,
            $entry("caf\xc3\xa9", 'x', more: ['sum' => 'c*']).$end, $entry('a', 'x', more: ['size' => "\x80".str_repeat("\0", 10)."\x01"]).$end, $entry('x', $pax('size', '3'), 'x').$entry('a', 'xyz', more: ['size' => $octal]).$end,
        ];
        $bad = [
            '', 'x', $end, 'no tar at all'.str_repeat('x', 600), substr($file, 0, 520), $file.'rest', gzencode($file.$entry('b', 'b')).'garbage', gzencode($file)."\x1f\x8b\x09\0", gzencode($file)."\x1f\x8b\x08\x20", "\x1f\x8b\x08", "\x1f\x8bgarbage garbage", substr(gzencode($file), 0, 40),
            substr_replace(gzencode($file.$end), 'XXXX', -8, 4), $entry('dist/', type: '5').$end, $entry('/etc/passwd', 'x').$end, $entry('../x', 'x').$end, $entry('a/../../x', 'x').$end, $entry('', 'x').$end,
            $entry('link', type: '2').$end, $entry('hard', type: '1').$end, $entry("caf\xc3\xa9".str_repeat('y', 90), type: '3').$end, $entry('x', str_repeat('z', 200), 'L').$entry('a', type: '2').$end, $entry('x', str_repeat('z', 4097), 'L').$file.$end, $entry('dir', 'x', '5').$end,
            $entry('x', "a\0b", 'L').$file.$end, $entry('x', $pax('path', "a\0b"), 'x').$file.$end, $entry('x', $pax('size', '-1'), 'x').$file.$end, $entry('x', $pax('GNU.sparse.major', '1'), 'x').$file.$end, $entry('x', '99 path=x', 'x').$file.$end,
            $entry('x', 'path=x', 'x').$file.$end, $entry('x', $pax('path', 'x'), 'g').$file.$end, $entry('a', 'x', more: ['size' => "\xff".str_repeat("\0", 11)]).$end, $entry('a', 'x', more: ['size' => "\x80".str_repeat("\xff", 11)]).$end,
            $entry('a', 'x', more: ['size' => 'nonsense   ']).$end, $entry('a', 'x', more: ['size' => sprintf('%012o', 1024 ** 3 * 6)]).$end, $entry('a', 'x', 'x', more: ['size' => sprintf("%011o\0", 1024 ** 2 + 1)]).$end,
        ];
        foreach ([[$good, 201], [$bad, 422]] as [$archives, $status]) {
            foreach ($archives as $archive) {
                $upload(['upload_id' => $id], $archive, $status);
            }
        }

        // The chunks arrive in another order. The files of a call are there before the next one.
        $third = intdiv(strlen($site), 3);
        foreach ([2 => 200, 0 => 200, 1 => 201] as $index => $status) {
            $upload(['upload_id' => $id, 'dztotalchunkcount' => 3, 'dzchunkindex' => $index], $index === 2 ? substr($site, 2 * $third) : substr($site, $index * $third, $third), $status);
            $disk = Storage::disk('local');
            $call->files(collect($disk->allFiles('chunks'))->mapWithKeys(fn (string $path): array => [$path => $disk->get($path)])->all());
        }
        $call->files([]);

        // The hourly limit
        // The limiter of PHP keeps its counts in the memory of the test, and Go reads them from Redis.
        $limit = "static-archive-upload-bytes:{$f->team->id}";
        RateLimiter::clear($limit);
        RateLimiter::increment($limit, 1200, 5 * 1024 ** 3);
        Cache::put($limit, 5 * 1024 ** 3, 1200);
        Cache::put("$limit:timer", now()->getTimestamp() + 1200, 1200);
        $upload(['upload_id' => $id], $site, 429);
        RateLimiter::clear($limit);
        Cache::forget($limit);
        Cache::forget("$limit:timer");

        // A team keeps three uploads.
        $call->files(array_fill_keys(array_map(fn (int $i): string => $staged("00000000-0000-4000-8000-00000000000$i").'/archive', range(1, 4)), $site));
        $upload(['upload_id' => '00000000-0000-4000-8000-000000000000'], $site, 201);

        // New sites
        $archive = '/api/v1/applications/archive';
        $place = ['project_uuid' => $f->project->uuid, 'server_uuid' => $f->server->uuid, 'environment_name' => $f->environment->name];
        $new = $place + ['name' => 'site', 'autogenerate_domain' => false];
        $call->files([$staged($id).'/archive' => $site]);
        foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404, 'granted' => 201, 'write' => 201] as $role => $status) {
            $call('POST', $archive, $new, $status, $role);
        }
        $call('POST', $archive, '{', 400);
        $call('POST', $archive, ['name' => 'x<', 'environment_name' => 1, 'autogenerate_domain' => 'x', 'force_domain_override' => 'x', 'is_spa' => 'x', 'upload_id' => 'x', 'domains' => 1, 'fqdn' => 'x', 'ports_exposes' => '1'], 422);
        $call('POST', $archive, ['environment_name' => null] + $new, 422);
        $call('POST', $archive, ['upload_id' => $id] + $new, 403, 'write');
        $call('POST', $archive, ['project_uuid' => 'missing'] + $new, 404);
        $call('POST', $archive, ['environment_name' => 'missing'] + $new, 404);
        $call('POST', $archive, ['environment_name' => null, 'environment_uuid' => $f->environment->uuid] + $new, 201);
        $call('POST', $archive, ['server_uuid' => $f->other->server->uuid] + $new, 404);
        $call('POST', $archive, ['server_uuid' => 'store-build'] + $new, 422);
        $call('POST', $archive, ['server_uuid' => 'store-empty'] + $new, 400);
        $call('POST', $archive, ['server_uuid' => 'store-two'] + $new, 400);
        $call('POST', $archive, ['server_uuid' => 'store-two', 'destination_uuid' => 'store-second'] + $new, 201);
        $call('POST', $archive, ['destination_uuid' => 'store-second'] + $new, 422);
        $call('POST', $archive, ['domains' => 'ftp://x.example.com'] + $new, 422);
        $call('POST', $archive, ['domains' => 'https://taken.example.com'] + $new, 409);
        $call('POST', $archive, ['domains' => 'https://taken.example.com', 'force_domain_override' => true] + $new, 201);
        $call('POST', $archive, ['domains' => 'https://New.example.com:3000/,http://b.example.com', 'is_spa' => true, 'description' => 'A site'] + $new, 201);
        $call('POST', $archive, ['upload_id' => '00000000-0000-4000-8000-000000000001'] + $new, 404);
        $call('POST', $archive, ['upload_id' => strtoupper($id)] + $new, 201);
        $call->random(['config_hash']);
        $call('POST', $archive, $place, 201);

        // Deployments
        $deploy = '/api/v1/applications/store-site/archive';
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'member' => 403, 'foreign' => 404, 'granted' => 201] as $role => $status) {
            $call('POST', $deploy, ['upload_id' => $id], $status, $role);
        }
        $call('POST', $deploy, ['upload_id' => 'x', 'name' => 'x'], 422);
        $call('POST', $deploy, null, 400);
        $call('POST', '/api/v1/applications/store-other-site/archive', ['upload_id' => $id], 404);
        $call('POST', '/api/v1/applications/store-taken/archive', ['upload_id' => $id], 422);
        $call('POST', $deploy, ['upload_id' => '00000000-0000-4000-8000-000000000001'], 404);
        $call('POST', $deploy, ['upload_id' => $id], 201);

        // Uploads through S3
        $call('POST', "$uploads/s3", null, 422);
        InstanceSettings::query()->whereKey(0)->update(['upload_s3_storage_id' => $f->uploads->id]);
        Cache::forget('instance_settings');
        $call->random(['upload_id']);
        $call->random(['url'], false);
        $call->files([]);
        $prepare = fn (?array $body, int $status, string $role = 'root') => $call('POST', "$uploads/s3", $body, $status, $role);
        foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'write' => 201] as $role => $status) {
            $prepare(null, $status, $role);
        }
        $prepare(['application_uuid' => ['x']], 422);
        $prepare(['application_uuid' => 'store-taken'], 404);
        $prepared = $prepare(['application_uuid' => 'store-site'], 201);
        $shape = '~^http://s3\.example\.com/bucket/coolify-uploads/static-archives/'.$f->team->id.'/'.$prepared['upload_id'].'\?X-Amz-Content-Sha256=UNSIGNED-PAYLOAD&X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=k%2F\d{8}%2Feu%2Fs3%2Faws4_request&X-Amz-Date=\d{8}T\d{6}Z&X-Amz-SignedHeaders=host&X-Amz-Expires=-?\d+&X-Amz-Signature=[0-9a-f]{64}$~';
        if (! preg_match($shape, $prepared['url'])) {
            $call->failures[] = 'The presigned URL has another form: '.$prepared['url'];
        }
        $upload(['upload_id' => $id], $site, 409);
        $key = "coolify-uploads/static-archives/{$f->team->id}/$id";
        $reference = fn (array $more = []) => $call->files([$staged($id).'/s3.json' => json_encode($more + ['s3_storage_id' => $f->uploads->id, 'key' => $key])]);
        $answer = fn (string $body, int $status = 200) => $call->outside(http: [
            ['match' => 'HEAD http', 'status' => $status, 'body' => '', 'headers' => ['Content-Length' => (string) strlen($body), 'ETag' => '"e"']],
            ['match' => 'GET http', 'status' => $status === 200 ? 206 : $status, 'body' => $body, 'headers' => ['Content-Type' => 'application/octet-stream']],
            ['match' => 'DELETE http', 'status' => 204, 'body' => ''],
        ]);
        $reference();
        $answer($site);
        $call('POST', $deploy, ['upload_id' => $id], 201);
        $call('POST', $archive, ['upload_id' => $id] + $new, 201);
        $answer('no tar'.str_repeat('x', 600));
        $call('POST', $deploy, ['upload_id' => $id], 422);
        $call('POST', $archive, ['upload_id' => $id] + $new, 422);
        $answer('', 404);
        $call('POST', $deploy, ['upload_id' => $id], 422);
        $reference(['s3_storage_id' => 999]);
        $call('POST', $deploy, ['upload_id' => $id], 422);
        $reference(['sha' => str_repeat('a', 40), 'is_gzip' => true, 'strip_components' => 1, 'file_count' => 2, 'total_bytes' => 3]);
        $call('POST', $deploy, ['upload_id' => $id], 201);
    },
];
