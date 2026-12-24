<?php

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\GitlabApp;
use App\Models\Server;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Webhooks;

$push = fn (array $changes = []): array => $changes + [
    'object_kind' => 'push', 'ref' => 'refs/heads/main', 'after' => Webhooks::COMMIT, 'project' => ['id' => 70, 'path_with_namespace' => 'acme/shop'], 'commits' => Webhooks::commits(),
];
$merge = fn (string $action, array $attributes = [], int $project = 70): array => [
    'object_kind' => 'merge_request', 'project' => ['id' => $project, 'path_with_namespace' => 'acme/shop'],
    'object_attributes' => $attributes + [
        'action' => $action, 'iid' => 12, 'title' => 'Add a page', 'url' => 'https://gitlab.com/acme/shop/-/merge_requests/12', 'source_branch' => 'page', 'target_branch' => 'main',
        'source_project_id' => 70, 'target_project_id' => 70, 'last_commit' => ['id' => Webhooks::COMMIT, 'message' => 'Change'],
    ],
];

return [
    'fixtures' => function (object $f): void {
        Webhooks::connect($f, 'deploy');
        $source = fn (string $uuid, ?string $token): GitlabApp => GitlabApp::forceCreate(['uuid' => $uuid, 'name' => $uuid, 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com', 'team_id' => $f->team->id, 'webhook_token' => $token]);
        $source('gitlab-none', null);
        $f->gitlab = $source('gitlab-app', 'gitlab-app-token');
        $f->legacy = $source('gitlab-legacy', 'legacy');
        DB::table('gitlab_apps')->where('id', $f->legacy->id)->update(['webhook_token' => 'gitlab-legacy-token']);
        Webhooks::applications($f, ['source_id' => $f->gitlab->id, 'source_type' => GitlabApp::class, 'repository_project_id' => 70]);
        $f->link = Webhooks::configLink($f, ['source_type' => GitlabApp::class, 'source_id' => $f->gitlab->id]);
    },
    'run' => function (object $f, Calls $call) use ($push, $merge): void {
        foreach (['/webhooks/source/gitlab/events', '/webhooks/source/gitlab/events/manual'] as $path) {
            $manual = str_ends_with($path, 'manual');
            $good = $manual ? Webhooks::SECRET : 'gitlab-app-token';
            $send = function (array|string $body, ?string $token = null, int $status = 200, array $headers = []) use ($call, $path, $good): void {
                Webhooks::reset();
                $call('POST', $path, $body, $status, 'anonymous', $headers + ['X-Gitlab-Token' => $token ?? $good, 'X-Gitlab-Event' => 'Push Hook']);
            };
            $kind = $manual ? 'application' : 'gitlab_app';

            // Events, tokens and fields
            foreach (['', '[]', '{', '"text"', '{"object_kind":"tag_push"}', '{"object_kind":["push"]}', 'payload=%7B%22object_kind%22%3A%22note%22%7D&x=1'] as $body) {
                $send($body);
            }
            $send($push(), '', $manual ? 200 : 401);
            $send($push(), 'wrong', $manual ? 200 : 401);
            foreach ([
                ['project' => ['id' => 71, 'path_with_namespace' => 'acme/other']], ['project' => ['id' => '70', 'path_with_namespace' => '/ACME/Shop/']], ['project' => ['id' => 0, 'path_with_namespace' => 'shop']],
                ['project' => ['id' => 2147483648, 'path_with_namespace' => 'acme/shop?x']], ['project' => 'x'], ['ref' => 'refs/tags/main'], ['ref' => 'refs/heads/0'], ['ref' => 5], ['ref' => 'refs/heads/missing'],
                ['after' => Webhooks::ZEROS], ['after' => null], ['after' => ''], ['after' => 'main; id'], ['after' => 7], ['commits' => null], ['commits' => []],
                ['commits' => Webhooks::commits('Fix [Skip CI]')], ['commits' => [...Webhooks::commits('[skip cd]'), ...Webhooks::commits('Work')]], ['commits' => Webhooks::commits('Docs', ['api/docs/a.md'])],
                ['commits' => Webhooks::commits('Docs', ['readme.md', 'api/docs/a.md', 'api/b/c.go'])],
            ] as $changes) {
                $send($push($changes));
            }
            $send($push());
            expect(Cache::get("transfer-finish:webhook:$kind:".($manual ? 'hook-deploy' : 'gitlab-app')))->toBe(now()->toIso8601String());
            // The same commit waits already, and a second server is busy.
            $call('POST', $path, $push(), 200, 'anonymous', ['X-Gitlab-Token' => $good]);
            $call('POST', $path, $push(['after' => Webhooks::BEFORE]), 200, 'anonymous', ['X-Gitlab-Token' => $good]);
            // The queue of the application is full.
            $settings = Server::query()->where('uuid', 'store-server')->sole()->settings;
            $limit = $settings->deployment_queue_limit;
            $settings->update(['deployment_queue_limit' => 1]);
            $call('POST', $path, $push(['after' => 'abcdef1']), 429, 'anonymous', ['X-Gitlab-Token' => $good]);
            $settings->update(['deployment_queue_limit' => $limit]);

            // Merge requests
            foreach ([[], ['source_project_id' => 99], ['title' => 'Draft [skip ci]'], ['last_commit' => ['id' => 'x']], ['last_commit' => null], ['iid' => 0], ['iid' => '13'], ['iid' => null], ['url' => 'javascript:x'], ['url' => null, 'iid' => 14],
                ['target_branch' => ''], ['target_branch' => 'develop', 'iid' => 15], ['title' => ['x']], ['action' => 'approved'], ['action' => null], ['action' => 5]] as $attributes) {
                $send($merge('open', $attributes));
            }
            foreach (['opened', 'synchronize', 'reopened', 'reopen', 'update'] as $action) {
                $send($merge($action));
            }
            ApplicationPreview::query()->update(['pending_approval_commit' => 'abcdef0']);
            $send($merge('update'));
            $send($merge('open', ['last_commit' => null]));
            Application::query()->where('uuid', 'hook-deploy')->sole()->settings->update(['is_pr_deployments_public_enabled' => true]);
            $send($merge('open', ['source_project_id' => 99]));
            $call->outside(ssh: [['match' => 'docker ps -a --filter name=', 'stdout' => 'helper'], ['match' => 'docker ps', 'stdout' => json_encode(['ID' => 'a1', 'Names' => 'shop-pr-12', 'Labels' => 'coolify.pullRequestId=12'])."\n".json_encode(['ID' => 'a2', 'Names' => 'shop', 'Labels' => 'coolify.pullRequestId=0'])]]);
            foreach (['close', 'closed', 'merge'] as $action) {
                $call('POST', $path, $merge($action, ['target_branch' => 'renamed']), 200, 'anonymous', ['X-Gitlab-Token' => $good]);
            }
            $call('POST', $path, $merge('close', ['iid' => 999]), 200, 'anonymous', ['X-Gitlab-Token' => $good]);
        }

        // System hooks, and a token that was saved before tokens were encrypted
        $app = '/webhooks/source/gitlab/events';
        Webhooks::reset();
        $system = ['X-Gitlab-Token' => 'gitlab-app-token', 'X-Gitlab-Event' => 'System Hook'];
        $call('POST', $app, ['event_name' => 'push', 'project_id' => 70] + $push(['object_kind' => null, 'project' => ['name' => 'x']]), 200, 'anonymous', $system);
        $body = $push(['project' => ['path_with_namespace' => 'acme/shop']]);
        unset($body['object_kind']);
        $call('POST', $app, ['event_name' => 'push', 'project_id' => 70] + $body, 200, 'anonymous', $system);
        $call('POST', $app, ['event_name' => 'user_create'], 200, 'anonymous', $system);
        $call('POST', $app, $push(), 200, 'anonymous', ['X-Gitlab-Token' => 'gitlab-legacy-token']);
        $call('POST', $app, $push(['project' => ['id' => '0']]), 401, 'anonymous', ['X-Gitlab-Token' => 'x']);
        $call('POST', $app, $push(['project' => ['id' => '0']]), 401, 'anonymous', ['X-Gitlab-Token' => 'y']);

        // A short secret locks after 30 different guesses. The same guess counts once.
        $manual = '/webhooks/source/gitlab/events/manual';
        Webhooks::reset();
        Application::query()->where('uuid', '!=', 'hook-deploy')->delete();
        Application::query()->where('uuid', 'hook-deploy')->sole()->update(['manual_webhook_secret_gitlab' => 'short']);
        foreach (['a', 'a', ...range(1, 28)] as $guess) {
            $call('POST', $manual, $push(), 200, 'anonymous', ['X-Gitlab-Token' => "guess-$guess"]);
        }
        $call('POST', $manual, $push(), 200, 'anonymous', ['X-Gitlab-Token' => 'guess-last']);
        foreach (['guess-more', 'short'] as $token) {
            $call('POST', $manual, $push(), 429, 'anonymous', ['X-Gitlab-Token' => $token]);
        }
        Application::query()->where('uuid', 'hook-deploy')->sole()->update(['manual_webhook_secret_gitlab' => null]);
        $call('POST', $manual, $push(), 200, 'anonymous', ['X-Gitlab-Token' => 'short']);
    },
];
