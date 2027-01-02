<?php

use App\Jobs\ApplicationPullRequestUpdateJob;
use App\Jobs\ProcessGithubPullRequestWebhook;
use App\Jobs\ServerLimitCheckJob;
use App\Jobs\SyncGithubDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Storage;
use Tests\Support\LaravelGoWrites\Support\Webhooks;

$model = fn (string $class, int $id): array => ['model' => $class, 'id' => $id];
$token = [
    ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'ghs_token', 'expires_at' => '2030-01-01T00:00:00Z']],
];
$message = fn (string $text): array => ['match' => '/commits/', 'body' => ['commit' => ['message' => $text]]];
$files = fn (array $names): array => ['match' => '/files', 'body' => array_map(fn (string $name): array => ['filename' => $name], $names)];
$requests = fn (array $result): string => implode("\n", array_map(fn (array $call): string => json_encode($call, JSON_UNESCAPED_SLASHES), $result['outside']['http']));
$application = fn (array $values, int $id = 1): Closure => fn () => DB::table('applications')->where('id', $id)->update($values);

/** A pull request event of application 1 with ID 51. */
$pull = fn (string $action, array $args = [], array $case = []): array => $case + [
    'job' => ProcessGithubPullRequestWebhook::class,
    'args' => $args + [
        'applicationId' => 1, 'githubAppId' => 7, 'action' => $action, 'pullRequestId' => 51, 'pullRequestHtmlUrl' => 'https://github.com/acme/shop/pull/51', 'pullRequestTitle' => 'Add a page',
        'beforeSha' => null, 'afterSha' => null, 'commitSha' => Webhooks::COMMIT, 'fullName' => 'acme/shop', 'isForkPullRequest' => false,
    ],
    'outcome' => 'done',
];
$rows = fn (string $table): Closure => fn (array $result) => expect($result['rows'])->toHaveKey($table);
$says = fn (string ...$texts): Closure => fn (array $result) => expect(json_encode($result['rows'], JSON_UNESCAPED_SLASHES))->toContain(...$texts);

// PHP fails a job with a missing model before it runs, so there is no attempt to compare.
$untouched = fn (array $result) => expect(array_keys($result['rows']))->toBe(['failed_jobs']);

/** A comment on the pull request 60 of application 1, or on another preview. */
$comment = fn (string $status, array $case = []): array => $case + [
    'job' => ApplicationPullRequestUpdateJob::class,
    'args' => ['application' => $model('Application', $case['application'] ?? 1), 'preview' => $model('ApplicationPreview', $case['preview'] ?? 1), 'status' => $status, 'deployment_uuid' => 'deploy-preview'],
    'http' => [...$token, ['match' => '/comments', 'status' => 201, 'body' => ['id' => 9001]]],
    'outcome' => 'done',
];
/** The sync of a deployment. 1 is a deployment of the branch, 2 of the pull request 60, 3 of a Compose application. */
$sync = fn (int $id, array $case = []): array => $case + [
    'job' => SyncGithubDeploymentJob::class,
    'args' => ['deploymentQueueId' => $id, 'deactivate' => $case['deactivate'] ?? false],
    'http' => [
        ...$token,
        ['match' => '/pulls/60', 'body' => ['head' => ['ref' => 'page', 'sha' => strtoupper(Webhooks::COMMIT), 'repo' => ['full_name' => 'Acme/shop']], 'base' => ['repo' => ['full_name' => 'acme/shop']]]],
        ['match' => '/statuses', 'status' => 201, 'body' => ['id' => 1]],
        ['match' => '/deployments', 'status' => 201, 'body' => ['id' => 7001]],
    ],
    'outcome' => 'done',
];
$deployment = fn (int $id, array $values): Closure => fn () => DB::table('application_deployment_queues')->where('id', $id)->update($values);
$limit = fn (?int $limit, array $case = []): array => $case + [
    'job' => ServerLimitCheckJob::class,
    'args' => ['team' => $model('Team', 5)],
    'before' => function () use ($limit) {
        config(['constants.coolify.self_hosted' => false]);
        DB::table('teams')->where('id', 5)->update(['custom_server_limit' => $limit]);
    },
    'env' => ['COOLIFY_CLOUD' => 'true'],
    'outcome' => 'done',
];

return [
    // These jobs must change nothing.
    'idle' => [
        'skips an application without preview deployments',
        'skips other actions',
        'skips a missing application',
        'closes a pull request without a preview',
        'does not comment for a public source',
        'does not comment without a source',
        'does not repeat a state',
        'does not report a waiting deployment',
        'does not report a deployment that never started',
        'does not report a cancelled unknown deployment',
        'keeps an inactive deployment',
        'skips an app without the permission',
        'skips a missing deployment',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
        Team::factory()->create(['id' => 0]);
        $team = Team::factory()->create(['id' => 5]);
        $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/team']);
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
        $key = PrivateKey::factory()->create(['team_id' => 5, 'private_key' => $pem]);
        foreach ([1 => 'deploy', 2 => 'root', 3 => 'root', 4 => 'root'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server $id", 'team_id' => 5, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id, 'created_at' => "2026-02-0$id 00:00:00"]);
        }
        DB::table('servers')->where('id', 4)->update(['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])]);
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        $project = Project::factory()->create(['uuid' => 'project', 'team_id' => 5]);
        $environment = Environment::factory()->create(['uuid' => 'environment', 'project_id' => $project->id]);
        foreach ([7 => ['deployments' => 'write'], 8 => ['is_public' => true], 9 => ['deployments' => 'read']] as $id => $values) {
            GithubApp::forceCreate($values + [
                'id' => $id, 'uuid' => "github-$id", 'name' => "github $id", 'team_id' => 5, 'private_key_id' => $key->id, 'app_id' => 1234, 'installation_id' => 99,
                'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'is_public' => false,
            ]);
        }
        $docker = StandaloneDocker::query()->where('server_id', 1)->firstOrFail();
        $place = [
            'environment_id' => $environment->id, 'destination_id' => $docker->id, 'destination_type' => $docker->getMorphClass(),
            'source_id' => 7, 'source_type' => GithubApp::class, 'git_repository' => 'acme/shop', 'git_branch' => 'main', 'git_commit_sha' => 'HEAD',
        ];
        Application::factory()->create(['id' => 1, 'uuid' => 'app', 'name' => 'shop', 'fqdn' => 'https://shop.example.com,https://www.example.com', ...$place]);
        Application::factory()->create([
            'id' => 2, 'uuid' => 'stack', 'name' => 'stack', 'build_pack' => 'dockercompose', 'fqdn' => null, 'compose_parsing_version' => '5',
            'docker_compose_raw' => "services:\n  web:\n    image: nginx\n    environment:\n      - SERVICE_FQDN_WEB_80\n  api:\n    image: nginx\n",
            'docker_compose_domains' => json_encode(['web' => ['domain' => ''], 'api' => ['domain' => ' https://api.example.com,https://b.example.com']]), ...$place,
        ]);
        DB::table('application_settings')->update(['is_preview_deployments_enabled' => true]);
        ApplicationPreview::forceCreate(['id' => 1, 'uuid' => 'preview', 'application_id' => 1, 'pull_request_id' => 60, 'pull_request_html_url' => 'https://github.com/acme/shop/pull/60', 'git_type' => 'github', 'fqdn' => 'https://60.shop.example.com']);
        ApplicationPreview::forceCreate([
            'id' => 2, 'uuid' => 'preview-stack', 'application_id' => 2, 'pull_request_id' => 61, 'pull_request_html_url' => 'https://github.com/acme/shop/pull/61', 'git_type' => 'github',
            'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://61.web.example.com, https://x.example.com'], 'db' => ['domain' => null], 'api' => ['domain' => 'http://61.api.example.com']]),
        ]);
        foreach ([1 => [1, 0, 'finished'], 2 => [1, 60, 'in_progress'], 3 => [2, 0, 'finished']] as $id => [$app, $pullRequest, $status]) {
            ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate([
                'id' => $id, 'application_id' => $app, 'pull_request_id' => $pullRequest, 'deployment_uuid' => $id === 2 ? 'deploy-preview' : "deploy-$id", 'status' => $status, 'commit' => Webhooks::COMMIT,
                'server_id' => 1, 'destination_id' => $docker->id, 'horizon_job_worker' => 'worker', 'application_name' => 'shop',
            ]));
        }
        foreach (['application_previews', 'application_deployment_queues'] as $table) {
            DB::statement("SELECT setval(pg_get_serial_sequence('$table', 'id'), 100)");
        }
    },

    'cases' => [
        // Pull requests
        'deploys a new pull request' => $pull('opened', [], ['http' => [...$token, $message('Add a page'), $files(['api/main.go'])], 'check' => $says('github.com/acme/shop/pull/51', 'in_progress')]),
        'deploys a new commit of a pull request' => $pull('synchronize', ['pullRequestId' => 60, 'beforeSha' => Webhooks::BEFORE, 'afterSha' => Webhooks::COMMIT, 'commitSha' => str_repeat('a', 40)], [
            'http' => [...$token, $message('Change'), ['match' => '/compare/', 'body' => ['files' => [['filename' => 'b.md', 'previous_filename' => 'api/a.go']]]]],
            'before' => $application(['watch_paths' => ' /api/**']), 'check' => $rows('application_deployment_queues'),
        ]),
        'deploys a Compose application' => $pull('reopened', ['applicationId' => 2], ['http' => $token, 'check' => $says('51.api.example.com')]),
        'deploys without a GitHub App' => $pull('opened', ['githubAppId' => null], ['check' => $rows('application_previews')]),
        'deploys when the GitHub App is gone' => $pull('opened', ['githubAppId' => 404]),
        'asks for the approval of a fork' => $pull('opened', ['isForkPullRequest' => true], [
            'http' => $token, 'before' => fn () => DB::table('application_settings')->update(['is_pr_deployments_public_enabled' => true]), 'check' => $rows('application_previews'),
        ]),
        'skips a fork' => $pull('opened', ['isForkPullRequest' => true], ['http' => $token, 'check' => $says('comes from a fork', 'skipped')]),
        'skips a title with a marker' => $pull('opened', ['pullRequestTitle' => 'Docs [skip ci]'], ['check' => $says('skip marker')]),
        'skips a commit with a marker' => $pull('synchronize', [], ['http' => [...$token, $message("Docs\n\n[skip cd]")], 'check' => $says('skip marker')]),
        'skips files outside the watch paths' => $pull('opened', [], [
            'http' => [...$token, $files(array_map(fn (int $i): string => "docs/$i.md", range(1, 60)))], 'before' => $application(['watch_paths' => "/api/**\n\n!api/docs/**"]),
            'check' => $says('Watch paths: api/**, !api/docs/**', 'Changed files (60): docs/1.md', 'docs/50.md, ...'),
        ]),
        'skips a synchronization without commits' => $pull('synchronize', [], ['http' => $token, 'before' => $application(['watch_paths' => 'api/**']), 'check' => $says('Changed files (0):')]),
        'deploys when GitHub lists no files' => $pull('opened', [], [
            'http' => [...$token, ['match' => '/files', 'status' => 404, 'body' => ['message' => 'Not Found']]], 'before' => $application(['watch_paths' => 'api/**']), 'check' => $rows('application_previews'),
        ]),
        'skips an application without preview deployments' => $pull('opened', [], ['before' => fn () => DB::table('application_settings')->update(['is_preview_deployments_enabled' => false])]),
        'skips other actions' => $pull('edited'),
        'skips a missing application' => $pull('opened', ['applicationId' => 404]),
        'keeps the pending approval of the same commit' => $pull('synchronize', ['pullRequestId' => 60], [
            'http' => [...$token, $message('Change')], 'before' => fn () => DB::table('application_previews')->where('id', 1)->update(['pending_approval_commit' => Webhooks::COMMIT]),
            'check' => fn (array $result) => expect($result['rows']['application_previews']['changed'][1] ?? [])->not->toHaveKey('pending_approval_commit'),
        ]),
        'closes a preview' => $pull('closed', ['pullRequestId' => 60], [
            'http' => [...$token, ['match' => '/comments/', 'status' => 204]], 'before' => fn () => DB::table('application_previews')->where('id', 1)->update(['pull_request_issue_comment_id' => 9001]),
            'ssh' => [['match' => 'docker ps', 'stdout' => json_encode(['ID' => 'c60', 'Names' => 'app-pr-60', 'Labels' => 'coolify.pullRequestId=60'])]],
            'check' => fn (array $result) => expect($requests($result))->toContain('issues/comments/9001')->and(json_encode($result['queued']))->toContain('DeleteResourceJob')->and(json_encode($result['outside']['ssh']))->toContain('sudo docker rm -f'),
        ]),
        'closes a preview when GitHub is down' => $pull('close', ['pullRequestId' => 60], [
            'http' => [['match' => 'github.com', 'error' => 'connect']], 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('DeleteResourceJob'),
        ]),
        'closes a pull request without a preview' => $pull('closed'),

        // Comments
        ...collect(['queued', 'in_progress', 'finished', 'error', 'killed', 'cancelled', 'waiting_for_approval'])->mapWithKeys(fn (string $status): array => [
            "comments that a deployment is $status" => $comment($status, ['check' => fn (array $result) => expect($requests($result))->toContain('/issues/60/comments', 'coolify.example.com/project/project')]),
        ])->all(),
        'links the domains of a Compose preview' => $comment('finished', ['application' => 2, 'preview' => 2, 'check' => fn (array $result) => expect($requests($result))->toContain('[Open web](https://61.web.example.com) | [Open api](http://61.api.example.com) | ')]),
        'changes its comment' => $comment('error', ['before' => fn () => DB::table('application_previews')->where('id', 1)->update(['pull_request_issue_comment_id' => 9000])]),
        'creates a deleted comment again' => $comment('error', [
            'http' => [...$token, ['match' => '/comments/9000', 'status' => 404, 'body' => ['message' => 'Not Found']], ['match' => '/comments', 'status' => 201, 'body' => ['id' => 9001]]],
            'before' => fn () => DB::table('application_previews')->where('id', 1)->update(['pull_request_issue_comment_id' => 9000]), 'check' => $rows('application_previews'),
        ]),
        'deletes its comment' => $comment('closed', ['before' => fn () => DB::table('application_previews')->where('id', 1)->update(['pull_request_issue_comment_id' => 9000])]),
        'shows a passed image scan' => $comment('finished', ['before' => $deployment(2, ['scan_gate_result' => json_encode(['scan_ran' => true, 'blocked' => false])]), 'check' => fn (array $result) => expect($requests($result))->toContain('Image scan: passed.')]),
        'shows a blocked image scan' => $comment('error', ['before' => $deployment(2, ['scan_gate_result' => json_encode(['scan_ran' => true, 'blocked' => true])]), 'check' => fn (array $result) => expect($requests($result))->toContain('Image scan: blocked.')]),
        'ignores an error of a comment' => $comment('queued', ['http' => [...$token, ['match' => '/comments', 'status' => 500, 'body' => ['message' => 'down']]]]),
        'ignores a reply without an ID' => $comment('queued', ['http' => [...$token, ['match' => '/comments', 'status' => 201, 'body' => ['x' => 1]]]]),
        'does not comment for a public source' => $comment('queued', ['before' => $application(['source_id' => 8]), 'check' => fn (array $result) => expect($result['outside']['http'])->toBe([])]),
        'does not comment without a source' => $comment('queued', ['before' => $application(['source_id' => null, 'source_type' => null])]),
        'comments for a deleted application' => $comment('killed', ['before' => $application(['deleted_at' => now()]), 'check' => $rows('application_previews')]),
        'fails without the preview' => $comment('queued', ['preview' => 404, 'outcome' => 'failed', 'runtimes' => ['go'], 'check' => $untouched]),

        // GitHub deployments
        'reports a deployment' => $sync(1, ['check' => fn (array $result) => expect($requests($result))->toContain('environment_url', 'https://shop.example.com')]),
        'reports the head branch of a pull request' => $sync(2, ['check' => fn (array $result) => expect($requests($result))->toContain('shop (preview)', 'Coolify preview for PR #60')]),
        'reports the commit of an older deployment of a pull request' => $sync(2, ['before' => $deployment(2, ['commit' => Webhooks::BEFORE, 'status' => 'finished'])]),
        'reports the deployed commit of a fork' => $sync(2, [
            'http' => [...$token, ['match' => '/pulls/60', 'body' => ['head' => ['ref' => 'page', 'sha' => Webhooks::COMMIT, 'repo' => ['full_name' => 'another/shop']]]], ['match' => '/statuses', 'status' => 201, 'body' => []], ['match' => '/deployments', 'status' => 201, 'body' => ['id' => 7001]]],
            'before' => $deployment(2, ['commit' => Webhooks::BEFORE]), 'check' => fn (array $result) => expect($requests($result))->toContain(Webhooks::BEFORE),
        ]),
        'reports the head commit of a fork' => $sync(2, [
            'http' => [...$token, ['match' => '/pulls/60', 'body' => ['head' => ['ref' => 'page', 'sha' => Webhooks::COMMIT, 'repo' => null]]], ['match' => '/statuses', 'status' => 201, 'body' => []], ['match' => '/deployments', 'status' => 201, 'body' => ['id' => 7001]]],
            'before' => $deployment(2, ['commit' => 'HEAD']),
        ]),
        'reports a branch and a long wide name' => $sync(1, ['before' => function () {
            DB::table('application_deployment_queues')->where('id', 1)->update(['commit' => 'HEAD']);
            DB::table('applications')->where('id', 1)->update(['name' => str_repeat('界 ', 100)]);
        }]),
        'reports the domain of a Compose application' => $sync(3, ['check' => fn (array $result) => expect($requests($result))->toContain('https://api.example.com')]),
        'reports the domain of custom labels' => $sync(1, ['before' => function () {
            DB::table('application_settings')->update(['is_container_label_readonly_enabled' => false]);
            DB::table('applications')->where('id', 1)->update(['custom_labels' => base64_encode("traefik.enable=true\ntraefik.http.routers.x.rule=Host(`labels.example.com`)\ntraefik.http.routers.x.tls=true")]);
        }, 'check' => fn (array $result) => expect($requests($result))->toContain('https://labels.example.com')]),
        'updates a known deployment' => $sync(1, ['before' => $deployment(1, ['github_deployment_id' => 7001, 'github_deployment_state' => 'in_progress'])]),
        'reports a cancelled deployment' => $sync(2, ['before' => $deployment(2, ['github_deployment_id' => 7001, 'status' => 'cancelled-by-user'])]),
        'does not repeat a state' => $sync(1, ['before' => $deployment(1, ['github_deployment_id' => 7001, 'github_deployment_state' => 'success'])]),
        'does not report a waiting deployment' => $sync(1, ['before' => $deployment(1, ['status' => 'queued'])]),
        'does not report a deployment that never started' => $sync(1, ['before' => $deployment(1, ['status' => 'failed', 'horizon_job_worker' => null])]),
        'does not report a cancelled unknown deployment' => $sync(1, ['before' => $deployment(1, ['status' => 'cancelled-by-user'])]),
        'deactivates a deployment' => $sync(2, ['deactivate' => true, 'before' => $deployment(2, ['github_deployment_id' => 7001]), 'check' => fn (array $result) => expect($requests($result))->toContain('inactive')]),
        'marks an unknown deployment as inactive' => $sync(2, ['deactivate' => true, 'check' => $rows('application_deployment_queues')]),
        'keeps an inactive deployment' => $sync(2, ['before' => $deployment(2, ['github_deployment_state' => 'inactive', 'github_deployment_id' => 7001])]),
        'skips an app without the permission' => $sync(1, ['before' => $application(['source_id' => 9])]),
        'skips a missing deployment' => $sync(404),
        'keeps the ID when the status fails' => $sync(1, [
            'http' => [...$token, ['match' => '/statuses', 'status' => 422, 'body' => ['message' => 'Invalid']], ['match' => '/deployments', 'status' => 201, 'body' => ['id' => 7001]]],
            'outcome' => 'retried', 'check' => fn (array $result) => expect($result['retry after'])->toBe(10)->and($result['rows'])->toHaveKey('application_deployment_queues'),
        ]),
        'reports a deployment of a deleted application' => $sync(1, ['before' => $application(['deleted_at' => now()]), 'check' => $rows('application_deployment_queues')]),

        // Server limit
        'disables the newest servers' => $limit(1, ['check' => fn (array $result) => expect($result['rows']['server_settings']['changed'])->toHaveCount(2)->and(json_encode($result['queued']))->toContain('ForceDisabled')]),
        'deletes the old key files of the disabled servers' => $limit(1, [
            'before' => function () {
                config(['constants.coolify.self_hosted' => false]);
                DB::table('teams')->where('id', 5)->update(['custom_server_limit' => 1]);
                foreach ([1, 2, 3] as $id) {
                    Storage::disk('ssh-keys')->put("id.root@server-$id", 'key');
                }
            },
            'normalize' => fn (array $result): array => $result + ['keys' => Storage::disk('ssh-keys')->files()],
            'check' => fn (array $result) => expect($result['keys'])->toBe(['id.root@server-1']),
        ]),
        'uses the default limit' => $limit(null, ['check' => fn (array $result) => expect($result['rows']['server_settings']['changed'])->toHaveCount(1)]),
        'enables the servers again' => $limit(3, ['before' => function () {
            config(['constants.coolify.self_hosted' => false]);
            DB::table('teams')->where('id', 5)->update(['custom_server_limit' => 3]);
            DB::table('server_settings')->whereIn('server_id', [2, 4])->update(['force_disabled' => true]);
        }, 'check' => fn (array $result) => expect($result['rows']['server_settings']['changed'])->toHaveCount(1)->and(json_encode($result['queued']))->toContain('ForceEnabled')]),
        'has no limit on a self-hosted instance' => ['env' => [], 'before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['force_disabled' => true])] + $limit(1),
        'fails without the team' => ['args' => ['team' => $model('Team', 404)], 'outcome' => 'failed', 'runtimes' => ['go'], 'check' => $untouched] + $limit(1),
    ],
];
