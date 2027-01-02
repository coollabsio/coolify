<?php

use App\Models\Application;
use App\Models\GiteaApp;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Webhooks;

$push = fn (array $changes = []): array => $changes + [
    'ref' => 'refs/heads/main', 'after' => Webhooks::COMMIT, 'repository' => ['id' => 80, 'full_name' => 'acme/shop'], 'commits' => Webhooks::commits(),
];
$pull = fn (string|int|null $action, array $attributes = [], array $changes = []): array => $changes + [
    'action' => $action, 'number' => 21, 'repository' => ['id' => 80, 'full_name' => 'acme/shop'],
    'pull_request' => $attributes + [
        'title' => 'Add a page', 'html_url' => 'https://gitea.example.com/acme/shop/pulls/21',
        'head' => ['ref' => 'page', 'sha' => Webhooks::COMMIT, 'repo' => ['id' => 80]], 'base' => ['ref' => 'main', 'repo' => ['id' => 80]],
    ],
];

return [
    'fixtures' => function (object $f): void {
        Webhooks::connect($f);
        $source = fn (string $uuid, ?string $secret): GiteaApp => GiteaApp::forceCreate(['uuid' => $uuid, 'name' => $uuid, 'api_url' => 'https://gitea.example.com/api/v1', 'html_url' => 'https://gitea.example.com', 'team_id' => $f->team->id, 'webhook_secret' => $secret]);
        $source('gitea-none', null);
        $source('gitea-blank', ' ');
        $f->gitea = $source('gitea-app', 'gitea-app-secret');
        Webhooks::applications($f, ['source_id' => $f->gitea->id, 'source_type' => GiteaApp::class, 'repository_project_id' => 80]);
        Webhooks::application($f, 'hook-stack', [
            'source_id' => $f->gitea->id, 'source_type' => GiteaApp::class, 'repository_project_id' => 82, 'git_repository' => 'acme/stack', 'build_pack' => 'dockercompose', 'fqdn' => null, 'compose_parsing_version' => '5',
            'docker_compose_raw' => "services:\n  web:\n    image: nginx\n    environment:\n      - SERVICE_FQDN_WEB_80\n  api_v1:\n    image: nginx\n  db:\n    image: postgres:16\n",
            'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://web.example.com:8080,https://www.example.com/x'], 'api-v1' => ['domain' => 'http://api.example.com']]),
        ]);
        Webhooks::configLink($f, ['source_type' => GiteaApp::class, 'source_id' => $f->gitea->id]);
    },
    'run' => function (object $f, Calls $call) use ($push, $pull): void {
        foreach (['/webhooks/source/gitea/events', '/webhooks/source/gitea/events/manual'] as $path) {
            $manual = str_ends_with($path, 'manual');
            $secret = $manual ? Webhooks::SECRET : 'gitea-app-secret';
            $refused = $manual ? 200 : 401;
            $send = function (string $event, array|string $body, int $status = 200, array $headers = [], bool $reset = true) use ($call, $path, $secret): void {
                $body = is_array($body) ? json_encode($body) : $body;
                if ($reset) {
                    Webhooks::reset();
                }
                $call('POST', $path, $body, $status, 'anonymous', $headers + ['X-Gitea-Event' => $event, 'X-Hub-Signature-256' => 'sha256='.Webhooks::sign($body, $secret)]);
            };

            // Events and signatures
            foreach (['ping', 'issues', '', 'PUSH', '<b>x</b>'] as $event) {
                $send($event, $push());
            }
            foreach ([['X-Hub-Signature-256' => ''], ['X-Hub-Signature-256' => 'sha256=0000'], ['X-Hub-Signature-256' => 'sha1=0000']] as $headers) {
                $send('push', $push(), $refused, $headers);
            }
            $body = json_encode($push());
            foreach (['Gitea', 'Forgejo'] as $name) {
                Webhooks::reset();
                $call('POST', $path, $body, 200, 'anonymous', ["X-$name-Event" => 'push', "X-$name-Signature" => Webhooks::sign($body, $secret), 'X-Hub-Signature-256' => $manual ? 'sha256='.Webhooks::sign($body, $secret) : '']);
            }
            foreach (['', '{', '[]', 'payload='.urlencode($body)] as $raw) {
                $send('push', $raw);
            }

            // Pushes
            foreach ([
                [], ['repository' => ['id' => 81, 'full_name' => 'acme/other']], ['repository' => ['id' => 1.5, 'full_name' => 'shop']], ['repository' => null], ['ref' => 'refs/tags/main'], ['ref' => 'refs/heads/missing'],
                ['after' => Webhooks::ZEROS], ['deleted' => true], ['after' => null], ['after' => 'x y'], ['commits' => null], ['commits' => Webhooks::commits('Fix [skip ci]')], ['commits' => Webhooks::commits('Docs', ['api/docs/a.md'])],
            ] as $changes) {
                $send('push', $push($changes));
            }
            $send('push', $push());
            $send('push', $push(), reset: false);

            // Pull requests
            $send('pull_request', $pull('opened', [], ['repository' => ['id' => 82, 'full_name' => 'acme/stack']]));
            $send('pull_request', $pull('opened', ['base' => ['ref' => 'main', 'repo' => ['id' => 82]], 'head' => ['ref' => 'page', 'sha' => Webhooks::COMMIT, 'repo' => ['id' => 82]]], ['repository' => ['id' => 82, 'full_name' => 'acme/stack']]));
            foreach (['opened', 'synchronized', 'reopened', 'edited', null, 5] as $action) {
                $send('pull_request', $pull($action));
            }
            $head = fn (array $changes): array => ['head' => $changes + ['ref' => 'page', 'sha' => Webhooks::COMMIT, 'repo' => ['id' => 80]]];
            foreach ([
                $head(['repo' => ['id' => 99]]), $head(['repo' => null]), $head(['ref' => ' refs/pull/21/head']), $head(['ref' => '']), $head(['sha' => null]), $head(['sha' => 'x']), ['base' => ['ref' => null]],
                ['base' => ['ref' => 'main']], ['base' => ['ref' => 'develop', 'repo' => ['id' => 80]]], ['title' => 'Work [SKIP CD]'], ['title' => 5], ['html_url' => null], ['html_url' => 'ftp://x/y'],
            ] as $attributes) {
                $send('pull_request', $pull('opened', $attributes));
            }
            foreach ([['number' => 0], ['number' => '22'], ['number' => null], ['after' => Webhooks::BEFORE]] as $changes) {
                $send('pull_request', $pull('opened', $head(['sha' => null]), $changes));
            }
            Application::query()->where('uuid', 'hook-deploy')->sole()->settings->update(['is_pr_deployments_public_enabled' => true]);
            $send('pull_request', $pull('opened', $head(['ref' => 'refs/pull/21/head'])));
            $send('pull_request', $pull('closed', ['base' => ['ref' => 'renamed', 'repo' => ['id' => 80]]]), reset: false);
            $send('pull_request', $pull('closed'), reset: false);
            $send('pull_request', $pull('closed', [], ['number' => 999]), reset: false);
        }
    },
];
