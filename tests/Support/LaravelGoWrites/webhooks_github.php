<?php

use App\Models\Application;
use App\Models\GithubApp;
use App\Models\PrivateKey;
use Illuminate\Support\Facades\Cache;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Webhooks;

$push = fn (array $changes = []): array => $changes + [
    'ref' => 'refs/heads/main', 'before' => Webhooks::BEFORE, 'after' => Webhooks::COMMIT, 'installation' => ['id' => 500], 'repository' => ['id' => 90, 'full_name' => 'acme/shop'], 'commits' => Webhooks::commits(),
];
$pull = fn (mixed $action, array $attributes = [], array $changes = []): array => $changes + [
    'action' => $action, 'number' => 51, 'installation' => ['id' => 500], 'repository' => ['id' => 90, 'full_name' => 'acme/shop'],
    'pull_request' => $attributes + [
        'title' => 'Add a page', 'html_url' => 'https://github.com/acme/shop/pull/51',
        'head' => ['ref' => 'page', 'sha' => Webhooks::COMMIT, 'repo' => ['id' => 90, 'full_name' => 'acme/shop']], 'base' => ['ref' => 'main', 'repo' => ['id' => 90, 'full_name' => 'acme/shop']],
    ],
];

return [
    'fixtures' => function (object $f): void {
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
        $key = PrivateKey::create(['name' => 'github', 'team_id' => $f->team->id, 'private_key' => $pem]);
        $source = fn (string $uuid, array $attributes): GithubApp => GithubApp::forceCreate($attributes + [
            'uuid' => $uuid, 'name' => $uuid, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'team_id' => $f->team->id, 'is_public' => false,
            'app_id' => 400, 'installation_id' => 500, 'private_key_id' => $key->id, 'webhook_secret' => 'github-app-secret',
        ]);
        $source('github-first', ['installation_id' => 499]);
        $f->github = $source('github-app', []);
        $source('github-unsigned', ['app_id' => 401, 'webhook_secret' => null]);
        $source('github-public', ['app_id' => 402, 'is_public' => true]);
        Webhooks::applications($f, ['source_id' => $f->github->id, 'source_type' => GithubApp::class, 'repository_project_id' => 90]);
        Webhooks::configLink($f, ['source_type' => GithubApp::class, 'source_id' => $f->github->id]);
    },
    'run' => function (object $f, Calls $call) use ($push, $pull): void {
        foreach (['/webhooks/source/github/events', '/webhooks/source/github/events/manual'] as $path) {
            $manual = str_ends_with($path, 'manual');
            $secret = $manual ? Webhooks::SECRET : 'github-app-secret';
            $send = function (string $event, array|string $body, int $status = 200, array $headers = [], bool $reset = true) use ($call, $path, $secret): void {
                $body = is_array($body) ? json_encode($body) : $body;
                if ($reset) {
                    Webhooks::reset();
                }
                $call('POST', $path, $body, $status, 'anonymous', $headers + ['X-GitHub-Event' => $event, 'X-GitHub-Hook-Installation-Target-Id' => '400', 'X-Hub-Signature-256' => 'sha256='.Webhooks::sign($body, $secret)]);
            };

            // Events, sources and signatures
            foreach (['ping', 'issues', '', 'Push', 'installation', 'installation_repositories'] as $event) {
                $send($event, $push());
            }
            $send('installation', $push(['action' => 'new_permissions_accepted']));
            foreach ([['X-Hub-Signature-256' => ''], ['X-Hub-Signature-256' => 'sha256=0000'], ['X-GitHub-Hook-Installation-Target-Id' => '401'], ['X-GitHub-Hook-Installation-Target-Id' => '402'], ['X-GitHub-Hook-Installation-Target-Id' => '999']] as $headers) {
                $send('push', $push(), headers: $headers);
            }
            $body = json_encode($push());
            Webhooks::reset();
            $call('POST', $path, $body, 200, 'anonymous', ['X-GitHub-Event' => 'push', 'X-Hub-Signature-256' => 'sha256='.Webhooks::sign($body, $secret)]);
            foreach (['', '{', '[]', 'payload='.urlencode($body)] as $raw) {
                $send('push', $raw);
            }
            foreach (['499', 499, 77, null, 'x'] as $installation) {
                $send('push', $push(['installation' => ['id' => $installation]]));
            }

            // Pushes. GitHub tells the net change for the watch paths.
            $token = ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'ghs_token', 'expires_at' => '2030-01-01T00:00:00Z']];
            $zen = ['match' => '/zen', 'body' => 'ok', 'headers' => ['Date' => now()->toRfc7231String()]];
            $compare = fn (array $files): array => ['match' => '/compare/', 'body' => ['files' => $files]];
            foreach ([
                $compare([['filename' => 'readme.md']]), $compare([['filename' => 'b.md', 'previous_filename' => 'api/a.go']]), $compare(array_fill(0, 300, ['filename' => 'readme.md'])),
                ['match' => '/compare/', 'status' => 404, 'body' => ['message' => 'Not Found']], $compare([]),
            ] as $rule) {
                $call->outside(http: [$token, $zen, $rule]);
                $send('push', $push());
            }
            $send('push', $push(['before' => Webhooks::ZEROS]));
            $call->outside();
            foreach ([
                ['repository' => ['id' => 91, 'full_name' => 'acme/other']], ['repository' => ['id' => 'x', 'full_name' => 'shop']], ['repository' => ['full_name' => 'acme/shop']], ['repository' => ['id' => 90]], ['ref' => 'refs/tags/main'],
                ['ref' => 'refs/heads/missing'], ['after' => Webhooks::ZEROS, 'deleted' => true], ['after' => null], ['after' => 'x y'], ['commits' => null], ['commits' => Webhooks::commits('Fix [skip ci]')],
                ['commits' => Webhooks::commits('Docs', ['api/docs/a.md'])], ['before' => 'x'],
            ] as $changes) {
                $send('push', $push($changes));
            }
            $send('push', $push());
            $send('push', $push(), reset: false);

            // Pull requests
            foreach (['opened', 'synchronize', 'reopened', 'closed', 'edited', '', null, 5] as $action) {
                $send('pull_request', $pull($action));
            }
            $side = fn (string $side, array $changes): array => [$side => $changes + ['ref' => $side === 'head' ? 'page' : 'main', 'sha' => Webhooks::COMMIT, 'repo' => ['id' => 90, 'full_name' => 'acme/shop']]];
            foreach ([
                $side('head', ['repo' => ['id' => 91]]), $side('head', ['repo' => null]), $side('head', ['repo' => ['full_name' => 'ACME/Shop']]), $side('head', ['repo' => ['full_name' => 'acme/shop', 'fork' => true]]), $side('head', ['repo' => ['full_name' => 'x/shop']]),
                $side('head', ['repo' => ['id' => -1]]), $side('head', ['ref' => '']), $side('head', ['sha' => null]), $side('head', ['sha' => 'x']), $side('base', ['ref' => null]), $side('base', ['ref' => 'develop']), $side('base', ['ref' => 'missing']),
                ['title' => null], ['title' => 5], ['html_url' => null], ['html_url' => 'http://'],
            ] as $attributes) {
                $send('pull_request', $pull('opened', $attributes));
            }
            $send('pull_request', $pull('closed', $side('base', ['ref' => 'missing'])));
            foreach ([['number' => 0], ['number' => '52'], ['repository' => ['id' => 90, 'full_name' => 'x']], ['repository' => ['full_name' => 'acme/shop']], ['before' => Webhooks::BEFORE, 'after' => 'abcdef1'], ['before' => 'x']] as $changes) {
                $send('pull_request', $pull('opened', [], $changes));
            }
        }
        expect(Cache::get('transfer-finish:webhook:application:hook-deploy'))->toBeNull();
        Webhooks::reset();
        $body = json_encode($push());
        $call('POST', '/webhooks/source/github/events/manual', $body, 200, 'anonymous', ['X-GitHub-Event' => 'push', 'X-Hub-Signature-256' => Webhooks::sign($body)]);
        expect(Cache::get('transfer-finish:webhook:application:hook-deploy'))->toBe(now()->toIso8601String());

        // One redelivery of the same signed payload is one guess.
        Webhooks::reset();
        Application::query()->where('uuid', '!=', 'hook-deploy')->delete();
        Application::query()->where('uuid', 'hook-deploy')->sole()->update(['manual_webhook_secret_github' => 'short']);
        foreach ([1, 1, 2] as $guess) {
            $call('POST', '/webhooks/source/github/events/manual', $body, 200, 'anonymous', ['X-GitHub-Event' => 'push', 'X-Hub-Signature-256' => "sha256=$guess"]);
        }
        expect((int) Cache::get('manual-webhook-failures:github:127.0.0.1:hook-deploy'))->toBe(2);
    },
];
