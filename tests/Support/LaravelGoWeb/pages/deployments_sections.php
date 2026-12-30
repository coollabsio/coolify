<?php

use App\Models\Application;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use GuzzleHttp\Client;
use Illuminate\Filesystem\Filesystem;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;

/** Without a name, Go refuses a deployment of "app-shop", because it runs on two servers. */
const WEB_IMAGE = ['docker_registry_image_name' => 'registry.example.com/shop'];

/** Another application next to "app-shop"; its id. */
function webOtherApp(array $values = []): int
{
    $row = fn (string $table, array $changes): array => [...(array) DB::table($table)->where($table === 'applications' ? 'id' : 'application_id', webApp()->id)->first(), ...$changes];
    DB::table('applications')->insert($row('applications', ['id' => 990, 'uuid' => 'app-other', 'name' => 'other', ...$values]));
    DB::table('application_settings')->insert($row('application_settings', ['id' => 990, 'application_id' => 990]));

    return 990;
}

/** @param  array<int, array<string, string>>  $parts */
function webUpload(LaravelGoWebBrowser $browser, string $path, array $parts): LaravelGoWebReply
{
    return new LaravelGoWebReply($browser, (new Client)->request('POST', 'http://127.0.0.1:'.$browser->lab->port($browser->runtime).$path, [
        'http_errors' => false, 'allow_redirects' => false, 'timeout' => 20, 'multipart' => $parts,
        'headers' => ['Host' => LaravelGoWebLab::HOST, 'Accept' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest', 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']),
            'Cookie' => implode('; ', array_map(fn (string $name, string $value): string => "$name=$value", array_keys($browser->cookies), $browser->cookies))],
    ]));
}

function webApp(array $values = [], array $settings = []): Application
{
    $app = Application::where('uuid', 'app-shop')->sole();
    if (str_starts_with((string) ($values['git_https_password'] ?? ''), 'encrypted:')) {
        $values['git_https_password'] = substr($values['git_https_password'], 10);
    }
    if ($values !== []) {
        $app->forceFill($values)->saveQuietly();
    }
    if ($settings !== []) {
        DB::table('application_settings')->where('application_id', $app->id)->update($settings);
    }

    return $app;
}

/** Servers of the shop that answer SSH. */
function webServersWork(array $server = []): void
{
    static $key;
    $key ??= PrivateKey::generateNewKeyPair('ed25519')['private_key'];
    DB::table('private_keys')->insertOrIgnore(['id' => 900, 'uuid' => 'server-key', 'name' => 'Servers', 'private_key' => encrypt($key, false),
        'team_id' => webApp()->team()->id, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    DB::table('servers')->update(['private_key_id' => 900]);
    DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true]);
    if ($server !== []) {
        DB::table('servers')->update($server);
    }
}

function webImages(string $tag = 'aaaaaaa'): array
{
    $line = fn (string $name, string $created): string => "$name#$created +0000 UTC";
    $image = webApp()->docker_registry_image_name ?: 'app-shop';

    return [
        ['match' => 'docker images', 'stdout' => implode("\n", [$line("$image#$tag", '2026-05-01 10:00:00'), $line("$image#bbbbbbb", '2026-04-01 10:00:00'), $line("$image#pr-7", '2026-04-01 10:00:00'), $line("$image#<b>", '2026-03-01 10:00:00'), 'other#x#y'])],
        ['match' => 'docker ps', 'stdout' => json_encode(['ID' => 'c1', 'Names' => 'app-shop-1', 'Image' => "$image:$tag", 'State' => 'running', 'Labels' => 'coolify.managed=true,coolify.applicationId='.webApp()->id.',coolify.pullRequestId=0'])],
    ];
}

describe('rollback section', function () {
    it('has the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            webApp(settings: ['docker_images_to_keep' => 5]);
            DB::table('server_settings')->update(['disable_application_image_retention' => true]);
            $browser->login($user);
            $browser->visit(WEB_APP.'/rollback');
        });
    })->with(WEB_ACCESS);

    it('lists the images', function (string $user, array $server, ?array $ssh = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server, $ssh) {
            webServersWork($server);
            $browser->outside($ssh ?? optionalReplies(webImages()))->login($user);
            $browser->post(WEB_APP.'/rollback/images', [], WEB_JSON);
            $browser->post(WEB_APP.'/rollback/images', ['showToast' => true], WEB_JSON);
            $browser->post(WEB_APP.'/rollback/images', ['showToast' => 'x'], WEB_JSON);
        });
    })->with([
        'owner' => ['owner', []], 'member' => ['member', []], 'granted' => ['granted', []], 'no access' => ['undecided', []], 'other user' => ['owner', ['user' => 'ubuntu']],
        'failure' => ['owner', [], [['match' => 'docker', 'exit_code' => 1, 'stderr' => 'no <docker>']]],
    ]);

    it('lists the images of the registry', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            webApp(WEB_IMAGE);
            webDeployment('done-1', 'finished');
            $browser->login();
            $browser->post(WEB_APP.'/rollback/images', [], WEB_JSON);
        });
    });

    it('saves how many images stay', function (string $user, mixed $keep) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $keep) {
            $browser->login($user);
            $browser->post(WEB_APP.'/rollback/settings', ['dockerImagesToKeep' => $keep], WEB_JSON);
        });
    })->with([['owner', 7], ['owner', 2], ['owner', 101], ['owner', 'x'], ['owner', null], ['member', 7], ['granted', 7]]);

    it('deploys an image', function (string $user, ?string $commit, array $deployments = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $commit, $deployments) {
            webServersWork();
            webApp(WEB_IMAGE);
            foreach ($deployments as $uuid => $row) {
                webDeployment($uuid, 'finished', $row);
            }
            $browser->outside(optionalReplies(webImages()))->random(['deployment_uuid', 'redirect'])->login($user);
            $browser->post(WEB_APP.'/rollback/deploy', ['commit' => $commit], WEB_JSON);
        });
    })->with([
        'local image' => ['owner', 'bbbbbbb'], 'deployed commit' => ['owner', 'ccccccc', ['done-1' => ['commit' => 'ccccccc']]], 'unknown' => ['owner', 'ddddddd'],
        'not a reference' => ['owner', '--upload-pack=<x>'], 'empty' => ['owner', null], 'member' => ['member', 'bbbbbbb'], 'granted' => ['granted', 'bbbbbbb'],
    ]);

    it('refuses a full queue', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            webServersWork();
            webApp(WEB_IMAGE);
            DB::table('server_settings')->update(['deployment_queue_limit' => 1]);
            webDeployment('queued-1', 'queued');
            $browser->outside(webImages())->login();
            $browser->post(WEB_APP.'/rollback/deploy', ['commit' => 'bbbbbbb'], WEB_JSON);
        });
    });

    it('refuses an application on two servers without a Docker image name', function () {
        // An intended difference: PHP queues the deployment.
        inGo(function (LaravelGoWebBrowser $browser) {
            webServersWork();
            $browser->outside(webImages())->login();
            $reply = $browser->post(WEB_APP.'/rollback/deploy', ['commit' => 'bbbbbbb'], WEB_JSON);
            expect($reply->body)->toContain('Before deploying to multiple servers, you must first set a Docker image in the General tab.')
                ->and(DB::table('application_deployment_queues')->count())->toBe(0);
        });
    });
});

describe('webhooks section', function () {
    it('has the same props for each access', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path) {
            webApp(['manual_webhook_secret_github' => 'short', 'git_repository' => 'https://user:token@git.example.com/shop/app.git']);
            DB::table('instance_settings')->update(['fqdn' => 'https://panel.example.com/', 'is_api_enabled' => true]);
            $browser->login($user);
            $browser->visit("$path/webhooks");
        });
    })->with(WEB_ACCESS)->with([WEB_APP, WEB_SERVICE, WEB_DATABASE]);

    it('shows the webhook of each source', function (array $app, ?array $gitlab = null, array $instance = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($app, $gitlab, $instance) {
            if ($gitlab !== null) {
                $source = GitlabApp::forceCreate(['uuid' => 'gitlab-1', 'name' => 'GitLab', 'team_id' => webApp()->team()->id, 'api_url' => 'https://gitlab.example.com/api/v4', 'html_url' => 'https://gitlab.example.com', ...$gitlab]);
                $app += ['source_type' => $source->getMorphClass(), 'source_id' => $source->id];
            }
            webApp($app);
            if ($instance !== []) {
                DB::table('instance_settings')->update($instance);
            }
            foreach (['owner', 'granted'] as $user) {
                $browser->cookies = [];
                $browser->login($user);
                $browser->visit(WEB_APP.'/webhooks');
            }
        });
    })->with([
        'SSH repository' => [['git_repository' => 'git@github.com:shop/app.git'], null, ['public_ipv4' => '203.0.113.1']],
        'Dockerfile' => [['dockerfile' => 'FROM nginx'], null, ['public_ipv6' => '2001:db8::1']],
        'Docker image' => [['build_pack' => 'dockerimage']],
        'GitLab app' => [['git_repository' => 'shop/app'], []],
        'GitLab app of another team' => [['git_repository' => 'shop/app'], ['team_id' => 0]],
        'public GitLab' => [['git_repository' => 'shop/app'], ['team_id' => 0, 'is_public' => true]],
        'no source URL' => [['git_repository' => 'shop/app', 'source_type' => null, 'source_id' => null]],
    ]);

    it('saves the secrets', function (string $user, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form) {
            webApp(['manual_webhook_secret_github' => 'short', 'manual_webhook_secret_gitlab' => 'a long enough secret']);
            $browser->login($user);
            $browser->post(WEB_APP.'/webhooks', $form, WEB_JSON);
        });
    })->with([
        'keep short' => ['owner', ['githubManualWebhookSecret' => 'short', 'gitlabManualWebhookSecret' => 'another long secret', 'giteaManualWebhookSecret' => '']],
        'new short' => ['owner', ['githubManualWebhookSecret' => 'tiny', 'bitbucketManualWebhookSecret' => 'x', 'giteaManualWebhookSecret' => ['x']]],
        'clear' => ['owner', []], 'member' => ['member', []], 'granted' => ['granted', []],
    ]);

    it('makes a secret', function (string $user, mixed $provider) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $provider) {
            $browser->random(['secret', 'manual_webhook_secret_gitea', 'manual_webhook_secret_github'])->login($user);
            $browser->post(WEB_APP.'/webhooks/generate', ['provider' => $provider], WEB_JSON);
        });
    })->with([['owner', 'gitea'], ['owner', 'github'], ['owner', 'svn'], ['owner', null], ['member', 'gitea']]);
});

describe('site archive', function () {
    $tar = function (): string {
        $header = str_pad('index.html', 100, "\0").sprintf("%07o\0%07o\0%07o\0%011o\0%011o\0", 0644, 0, 0, 1, 0).'        0'.str_repeat("\0", 100)."ustar\0".'00'.str_repeat("\0", 247);
        $header = substr_replace($header, sprintf("%06o\0 ", array_sum(array_map(ord(...), str_split($header)))), 148, 8);

        return $header.str_pad('a', 512, "\0").str_repeat("\0", 1024);
    };

    it('deploys a staged upload', function (string $user, array $app, ?string $upload, bool $staged = true, bool $full = false) use ($tar) {
        $files = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $app, $upload, $staged, $full, $tar) {
            $application = webApp($app);
            $root = $lab->world->directory.'/storage/app';
            (new Filesystem)->deleteDirectory("$root/applications/app-shop");
            $directory = "$root/upload/static-archives/{$application->team()->id}/5f0c1a52-3f0f-4d5e-8a0e-0123456789ab";
            @mkdir($directory, 0700, true);
            $staged ? file_put_contents("$directory/archive", $tar()) : @unlink("$directory/archive");
            if ($full) {
                DB::table('server_settings')->update(['deployment_queue_limit' => 1]);
                webDeployment('queued-1', 'queued');
            }
            $browser->random(['deployment_uuid', 'redirect'])->login($user);
            $browser->post(WEB_APP.'/general/archive/deploy', ['uploadId' => $upload], WEB_JSON);

            return count(glob("$root/applications/app-shop/static-archives/*"));
        });
        expect($files)->toBe($user === 'owner' && $staged && ! $full && $upload === '5f0c1a52-3f0f-4d5e-8a0e-0123456789ab' && $app !== [] ? 1 : 0);
    })->with(function () {
        $id = '5f0c1a52-3f0f-4d5e-8a0e-0123456789ab';
        $site = ['is_archive_source' => true, 'build_pack' => 'static', ...WEB_IMAGE];

        return ['owner' => ['owner', $site, $id], 'member' => ['member', $site, $id], 'granted' => ['granted', $site, $id], 'expired' => ['owner', $site, $id, false], 'not an ID' => ['owner', $site, '../x'],
            'empty' => ['owner', $site, null], 'another kind' => ['owner', [], $id], 'full queue' => ['owner', $site, $id, true, true]];
    });

    it('takes an upload', function (string $user, ?string $application, ?string $file, array $fields = [], array $app = ['is_archive_source' => true, 'build_pack' => 'static']) use ($tar) {
        $id = '5f0c1a52-3f0f-4d5e-8a0e-0123456789ab';
        $staged = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $application, $file, $fields, $app, $tar, $id) {
            webApp($app);
            $root = $lab->world->directory.'/storage/app';
            (new Filesystem)->deleteDirectory("$root/upload/static-archives");
            $browser->login($user);
            $parts = [];
            foreach ($fields + ['upload_id' => strtoupper($id), 'application_uuid' => $application] as $name => $value) {
                $parts[] = ['name' => $name, 'contents' => (string) $value];
            }
            // A client sends the file last, and Dropzone sends it in chunks with the same ID.
            foreach ($file === 'chunks' ? str_split($tar(), 1000) : [$file === 'tar' ? $tar() : $file] as $i => $contents) {
                $chunk = $file === 'chunks' ? [['name' => 'dzchunkindex', 'contents' => "$i"], ['name' => 'dztotalchunkcount', 'contents' => '3'], ['name' => 'dzuuid', 'contents' => $id]] : [];
                webUpload($browser, '/upload/static-archive', [...$parts, ...$chunk, ...($contents === null ? [] : [['name' => 'file', 'contents' => $contents, 'filename' => 'site.tar']])]);
            }

            return array_map(fn (string $path): array => [Str::after($path, $root), sha1_file($path)], glob("$root/upload/static-archives/*/*/*"));
        });
        expect(count($staged))->toBe($user === 'owner' && in_array($file, ['tar', 'chunks'], true) && $fields === [] && $app !== [] && $application !== 'none' ? 1 : 0);
    })->with([
        'owner' => ['owner', 'app-shop', 'tar'], 'member' => ['member', 'app-shop', 'tar'], 'granted' => ['granted', 'app-shop', 'tar'], 'owner of two teams' => ['root', 'app-shop', 'tar'], 'another team' => ['undecided', 'app-shop', 'tar'],
        'new application' => ['owner', null, 'tar'], 'new application of a member' => ['member', null, 'tar'], 'missing' => ['owner', 'none', 'tar'], 'another kind' => ['owner', 'app-shop', 'tar', [], []],
        'chunks' => ['owner', 'app-shop', 'chunks'], 'no archive' => ['owner', 'app-shop', '<html>'], 'empty' => ['owner', 'app-shop', ''], 'no file' => ['owner', 'app-shop', null],
        'wrong ID' => ['owner', 'app-shop', 'tar', ['upload_id' => '../../x']], 'no ID' => ['owner', 'app-shop', 'tar', ['upload_id' => '']],
    ]);

    it('prepares an upload to S3', function (string $user, array $app, bool $configured) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $app, $configured) {
            webApp($app);
            if ($configured) {
                $id = DB::table('s3_storages')->insertGetId(['uuid' => 'uploads', 'name' => 'uploads', 'region' => 'eu', 'key' => encrypt('k', false), 'secret' => encrypt('s', false), 'bucket' => 'bucket', 'endpoint' => 'https://s3.example.com', 'team_id' => 0, 'is_usable' => true, 'created_at' => now(), 'updated_at' => now()]);
                DB::table('instance_settings')->update(['upload_s3_storage_id' => $id]);
            }
            $browser->random(['upload_id', 'url', 'expires_at'])->login($user);
            $browser->post(WEB_APP.'/general/archive/prepare-s3', [], WEB_JSON);
        });
    })->with(fn () => ['owner' => ['owner', ['is_archive_source' => true], true], 'no storage' => ['owner', ['is_archive_source' => true], false], 'another kind' => ['owner', [], true], 'member' => ['member', ['is_archive_source' => true], true]]);
});

function webNetwork(string $server): int
{
    return (int) DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('name', $server)->value('id'))->value('id');
}

/** @return array{networkId: int, serverId: int} */
function webPlace(string $server, ?string $network = null): array
{
    return ['networkId' => webNetwork($network ?? $server), 'serverId' => (int) DB::table('servers')->where('name', $server)->value('id')];
}

describe('servers and scaling sections', function () {
    it('have the same props for each access', function (string $user, string $page) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page) {
            webServersWork();
            DB::table('servers')->update(['proxy' => json_encode(['type' => 'TRAEFIK', 'status' => 'running']), 'detected_traefik_version' => 'v3.5.1']);
            DB::table('standalone_postgresqls')->update(['status' => 'exited:unhealthy', 'restart_count' => 4]);
            $browser->login($user);
            $browser->visit($page);
        });
    })->with(WEB_ACCESS)->with([WEB_APP.'/scaling', WEB_DATABASE.'/servers']);

    it('show each state', function (array $app, array $settings = [], array $server = [], bool $volume = false, bool $alone = true) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($app, $settings, $server, $volume, $alone) {
            webServersWork(['proxy' => json_encode(['type' => 'TRAEFIK', 'status' => 'running']), ...$server]);
            if ($alone) {
                DB::table('additional_destinations')->delete();
            }
            $application = webApp($app, $settings);
            if ($volume) {
                DB::table('local_persistent_volumes')->insert(['uuid' => 'volume-1', 'name' => 'data', 'mount_path' => '/data', 'resource_id' => $application->id, 'resource_type' => $application->getMorphClass(), 'created_at' => now(), 'updated_at' => now()]);
            }
            $browser->login();
            $browser->visit(WEB_APP.'/scaling');
        });
    })->with([
        'one server' => [[]], 'replicas' => [['replicas' => 3, 'load_balancer_strategy' => 'client_ip', 'sticky_session_max_age' => 90]],
        'Compose' => [['build_pack' => 'dockercompose']], 'port mapping' => [['ports_mappings' => '80:80']], 'container name' => [[], ['is_consistent_container_name_enabled' => true]],
        'own address' => [['custom_docker_run_options' => '--ip 10.0.0.2']], 'manual labels' => [[], ['is_container_label_readonly_enabled' => false]], 'volume' => [[], [], [], true],
        'Caddy' => [['sticky_session_max_age' => 3600], [], ['proxy' => json_encode(['type' => 'CADDY', 'status' => 'running'])]], 'no proxy' => [[], [], ['proxy' => json_encode(['type' => 'NONE'])]],
        'new Traefik' => [[], [], ['detected_traefik_version' => '3.6.0']], 'old Traefik' => [['load_balancer_strategy' => 'least_time'], [], ['detected_traefik_version' => 'v2.11']],
        'two servers' => [['status' => 'running:healthy'], [], [], false, false],
        'stopped after restarts' => [['status' => 'exited:unhealthy', 'container_present' => true, 'restart_limit_reached' => true, 'restart_count' => 2, 'max_restart_count' => 10]],
    ]);

    it('save the scaling', function (string $user, array $form, array $app = [], array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $app, $settings) {
            webServersWork(['proxy' => json_encode(['type' => 'TRAEFIK', 'status' => 'running']), 'detected_traefik_version' => '3.5.0']);
            DB::table('additional_destinations')->delete();
            webApp(['fqdn' => 'https://shop.example.com', 'ports_exposes' => '3000', ...$app], $settings);
            $browser->login($user);
            $browser->post(WEB_APP.'/scaling', ['replicas' => 2, 'loadBalancerStrategy' => 'round_robin', 'isStickySessionEnabled' => true, 'stickySessionCookieName' => 'shop', 'stickySessionMaxAge' => '3600', ...$form], WEB_JSON);
        });
    })->with([
        'owner' => ['owner', []], 'member' => ['member', []], 'granted' => ['granted', []], 'bad cookie' => ['owner', ['stickySessionCookieName' => 'A B']], 'hidden cookie' => ['owner', ['replicas' => 1, 'stickySessionCookieName' => 'A B', 'stickySessionMaxAge' => '']],
        'no cookie' => ['owner', ['stickySessionCookieName' => '']], 'long cookie' => ['owner', ['stickySessionCookieName' => str_repeat('a', 65)]], 'invalid' => ['owner', ['replicas' => 21, 'stickySessionMaxAge' => 5]],
        'text' => ['owner', ['replicas' => 'x', 'loadBalancerStrategy' => 'x', 'isStickySessionEnabled' => 'x']], 'unavailable strategy' => ['owner', ['loadBalancerStrategy' => 'client_ip']],
        'available strategy' => ['owner', ['loadBalancerStrategy' => 'least_connections', 'isStickySessionEnabled' => false]], 'Compose' => ['owner', [], ['build_pack' => 'dockercompose']],
        'manual labels' => ['owner', [], [], ['is_container_label_readonly_enabled' => false]],
    ]);

    it('change the servers', function (string $action, string $user, Closure $form, array $app = [], array $server = [], ?Closure $prepare = null, ?array $ssh = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action, $user, $form, $app, $server, $prepare, $ssh) {
            webServersWork($server);
            $application = webApp($app);
            $prepare?->__invoke();
            $container = fn (string $name): string => json_encode(['ID' => $name, 'Names' => $name, 'Image' => 'app-shop:1', 'State' => 'running', 'Labels' => "coolify.managed=true,coolify.applicationId=$application->id,coolify.pullRequestId=0"]);
            $browser->outside($ssh ?? [['match' => 'docker ps', 'stdout' => $container('app-shop-1')."\n".$container('app-shop-2'), 'optional' => true]])->random(['deployment_uuid', 'redirect'])->login($user);
            $browser->post(WEB_APP."/scaling/$action", $form(), WEB_JSON);
        });
    })->with(function () {
        $two = fn (): array => webPlace('node 2');
        $internal = fn (): array => webPlace('Internal');
        $foreign = fn (): array => webPlace('Foreign');
        $own = fn (): array => webPlace('Node 10');
        $off = fn () => DB::table('server_settings')->update(['is_reachable' => false]);

        return [
            'stop additional' => ['stop', 'owner', $two], 'stop primary' => ['stop', 'owner', $own], 'stop as other user' => ['stop', 'owner', $two, [], ['user' => 'ubuntu']], 'stop elsewhere' => ['stop', 'owner', $internal],
            'stop foreign' => ['stop', 'owner', $foreign], 'stop as member' => ['stop', 'member', $two], 'stop as granted' => ['stop', 'granted', $two], 'stop offline' => ['stop', 'owner', $two, [], [], $off], 'stop nothing' => ['stop', 'owner', fn () => []],
            'stop fails' => ['stop', 'owner', $two, [], [], null, [['match' => 'docker ps', 'exit_code' => 1, 'stderr' => 'no <docker>']]],
            'redeploy without an image' => ['redeploy', 'owner', $two], 'redeploy' => ['redeploy', 'owner', $two, WEB_IMAGE], 'redeploy primary' => ['redeploy', 'owner', $own, WEB_IMAGE], 'redeploy elsewhere' => ['redeploy', 'owner', $internal, WEB_IMAGE],
            'redeploy wrong network' => ['redeploy', 'owner', fn () => webPlace('node 2', 'Node 10'), WEB_IMAGE], 'redeploy foreign' => ['redeploy', 'owner', $foreign, WEB_IMAGE], 'redeploy offline' => ['redeploy', 'owner', $two, WEB_IMAGE, [], $off],
            'redeploy as member' => ['redeploy', 'member', $two, WEB_IMAGE], 'redeploy twice' => ['redeploy', 'owner', $own, WEB_IMAGE, [], fn () => webDeployment('queued-1', 'queued', ['commit' => 'HEAD', 'only_this_server' => true])],
            'promote' => ['promote', 'owner', $two], 'promote elsewhere' => ['promote', 'owner', $internal], 'promote wrong network' => ['promote', 'owner', fn () => webPlace('node 2', 'Node 10')], 'promote as member' => ['promote', 'member', $two],
            'add' => ['add', 'owner', $internal], 'add again' => ['add', 'owner', $two], 'add foreign' => ['add', 'owner', $foreign], 'add build server' => ['add', 'owner', $internal, [], [], fn () => DB::table('server_settings')->update(['server_role' => 'build'])],
            'add to replicas' => ['add', 'owner', $internal, ['replicas' => 2]], 'add as granted' => ['add', 'granted', $internal],
            'add other proxy' => ['add', 'owner', $internal, [], ['proxy' => '{"type":"TRAEFIK"}'], fn () => DB::table('servers')->where('name', 'Internal')->update(['proxy' => '{"type":"CADDY"}'])],
            'remove' => ['remove', 'owner', fn () => $two() + ['password' => LARAVEL_GO_WEB_PASSWORD]], 'remove without the password' => ['remove', 'owner', fn () => $two() + ['password' => 'x']],
            'remove main' => ['remove', 'owner', fn () => $own() + ['password' => LARAVEL_GO_WEB_PASSWORD]], 'remove offline' => ['remove', 'owner', fn () => $two() + ['password' => LARAVEL_GO_WEB_PASSWORD], [], [], $off],
            'remove foreign' => ['remove', 'owner', fn () => $foreign() + ['password' => LARAVEL_GO_WEB_PASSWORD]], 'remove as member' => ['remove', 'member', $two],
        ];
    });

    it('does not remove an application from a server without it', function () {
        // An intended difference: PHP connects to each server of the team.
        inGo(function (LaravelGoWebBrowser $browser) {
            webServersWork();
            webApp();
            $browser->login();
            $reply = $browser->post(WEB_APP.'/scaling/remove', webPlace('Internal') + ['password' => LARAVEL_GO_WEB_PASSWORD], WEB_JSON);
            expect($reply->status)->toBe(404)->and($reply->body)->not->toContain('Internal');
        });
    });
});
