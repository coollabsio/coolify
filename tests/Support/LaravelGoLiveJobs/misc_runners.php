<?php

use App\Jobs\CleanupGithubRunnerJob;
use App\Jobs\DeregisterGithubRunnerJob;
use App\Jobs\ProvisionGithubRunnerJob;
use App\Jobs\ReconcileGithubRunnersJob;
use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\GithubRunnerExecution;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Support\Facades\DB;

$execution = fn (int $id): array => ['executionId' => $id];
$ssh = fn (array $result): string => json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES);
$http = fn (array $result): string => json_encode($result['outside']['http'], JSON_UNESCAPED_SLASHES);
$queued = fn (array $result): string => json_encode($result['queued']);
$row = fn (array $result, int $id, string $column) => $result['rows']['github_runner_executions']['changed'][$id][$column][1] ?? null;
$token = ['match' => '/access_tokens', 'body' => ['token' => 'installation-token']];
$jit = ['match' => '/generate-jitconfig', 'body' => ['runner' => ['id' => 501], 'encoded_jit_config' => 'c2VjcmV0']];
$group = ['match' => '/actions/runner-groups', 'body' => ['id' => 31]];
$job = ['match' => '/actions/jobs/', 'body' => ['status' => 'in_progress', 'run_id' => 900]];
$cancel = ['match' => '/actions/runs/900/cancel', 'status' => 202];
$ready = ['match' => 'docker version', 'sequence' => [['stdout' => ''], ['stdout' => '29.8.0']]];
$containers = ['match' => 'docker ps -a --filter label=coolify.githubRunner', 'stdout' => implode("\n", [
    'runneridle coolify-runner-runneridle running server-1', 'runneridle coolify-runner-runneridle-dind running server-1', 'runnerrunning coolify-runner-runnerrunning exited server-1',
    'runnerold coolify-runner-runnerold running', 'orphan1 coolify-runner-orphan1 running server-1', 'orphan2 coolify-runner-orphan2-dind exited', 'foreign coolify-runner-foreign running other-server',
    "bad'uuid coolify-runner-x running server-1", 'too few', 'runnerelsewhere coolify-runner-runnerelsewhere running server-1',
])];

return [
    // These jobs must change nothing.
    'idle' => [
        'keeps a job without a matching server in the queue',
        'keeps a pull request job in the queue',
        'keeps a job in the queue while every server is full',
        'does nothing for a running execution',
        'does nothing for a deleted execution',
        'does nothing for a runner that is gone',
        'ignores a GitHub App that is gone',
        'skips a runner server that is not usable',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        Team::factory()->create(['id' => 0]);
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]), $pem);
        $appKey = PrivateKey::factory()->create(['team_id' => 0, 'private_key' => $pem, 'is_git_related' => true]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        // Server 0 is the Coolify host, server 1 has a sudo user, server 3 is not usable, and server 5 only runs deployments.
        foreach ([0 => 'root', 1 => 'deploy', 2 => 'root', 3 => 'root', 4 => 'root', 5 => 'root'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server-$id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        DB::table('server_settings')->where('server_id', 3)->update(['is_usable' => false]);
        DB::table('server_settings')->where('server_id', 5)->update(['server_role' => 'deployment']);
        $app = fn (int $id, array $more = []) => GithubApp::forceCreate(['id' => $id, 'uuid' => "app-$id", 'name' => "app-$id", 'team_id' => 0, 'private_key_id' => $appKey->id, 'app_id' => 1234, 'installation_id' => 99,
            'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'organization' => 'acme inc', 'runner_group_id' => 30, ...$more]);
        $app(1);
        $app(2, ['runner_group_id' => null]);
        $app(3, ['organization' => null]);
        // App 1 has free runners on servers 1 and 2. App 2 uses server 4 with a Docker sidecar.
        foreach ([0 => [1, []], 1 => [1, ['max_runners' => 5]], 2 => [1, ['max_runners' => 5, 'docker_mode' => 'none', 'runner_image' => "acme/runner's:1", 'cpu_limit' => '1.5', 'memory_limit' => '2g']],
            3 => [1, []], 4 => [2, ['docker_mode' => 'sysbox', 'allow_pull_requests' => true, 'labels' => ['Big', 'gpu']]], 5 => [1, []]] as $server => [$githubApp, $more]) {
            GithubRunnerConfig::forceCreate(['id' => $server + 10, 'uuid' => "config-$server", 'server_id' => $server, 'github_app_id' => $githubApp, 'labels' => ['Coolify'], 'is_enabled' => true, 'docker_mode' => 'dind', ...$more]);
        }
        $run = fn (int $id, string $uuid, string $status, array $more = []) => GithubRunnerExecution::forceCreate(['id' => $id, 'uuid' => $uuid, 'github_app_id' => 1, 'status' => $status, 'trigger_workflow_job_id' => 1000 + $id,
            'labels' => ['self-hosted', 'COOLIFY'], 'repository_full_name' => 'acme inc/shop #1', 'queued_at' => now()->addDays(3)->addHours(5), ...$more]);
        $run(1, 'waiting', 'queued');
        $run(2, 'waitinglong', 'queued', ['queued_at' => now()]);
        $run(3, 'nomatch', 'queued', ['labels' => ['self-hosted', 'coolify', 'arm64']]);
        $run(4, 'pullrequest', 'queued', ['is_pull_request' => true]);
        $run(5, 'gpu', 'queued', ['github_app_id' => 2, 'labels' => ['gpu', 'linux'], 'is_pull_request' => true]);
        $run(6, 'noorganization', 'queued', ['github_app_id' => 3]);
        $on = ['github_runner_config_id' => 11, 'server_id' => 1];
        $run(11, 'runneridle', 'idle', [...$on, 'runner_name' => 'coolify-runner-runneridle', 'runner_id' => 41, 'ready_at' => now()->addDays(3)->addHours(4)]);
        $run(12, 'runnerrunning', 'running', [...$on, 'runner_id' => 42, 'workflow_job_id' => 777, 'started_at' => now()->addDays(3)->addHours(5)]);
        $run(13, 'runnerold', 'running', [...$on, 'runner_id' => 43, 'workflow_job_id' => 778, 'started_at' => now()]);
        $run(14, 'runnerstarting', 'provisioning', $on);
        $run(15, 'runnercompleted', 'completed', [...$on, 'runner_id' => 45, 'workflow_job_id' => 779, 'started_at' => now(), 'completed_at' => now()]);
        $run(16, 'runnerelsewhere', 'idle', ['server_id' => 2, 'github_runner_config_id' => 12]);
        $run(17, 'runnergone', 'running', ['runner_id' => 47]);
    },

    'cases' => [
        'starts a runner on the least busy server' => [
            'job' => ProvisionGithubRunnerJob::class,
            'args' => $execution(1),
            'http' => [$token, $jit],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($row($result, 1, 'status'))->toBe('idle')->and($row($result, 1, 'server_id'))->toBe(2)->and($row($result, 1, 'runner_id'))->toBe(501)
                ->and($ssh($result))->toContain('--cpus', 'ACTIONS_RUNNER_HOOK_JOB_STARTED', 'acme/runner', '--pids-limit 4096')->and($ssh($result))->not->toContain('c2VjcmV0'),
        ],
        'starts a runner with a Docker sidecar and sudo' => [
            'job' => ProvisionGithubRunnerJob::class,
            'args' => $execution(1),
            'before' => fn () => DB::table('github_runner_configs')->where('id', 12)->update(['is_enabled' => false]),
            'ssh' => [$ready],
            'http' => [$token, $jit],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($row($result, 1, 'server_id'))->toBe(1)->and($ssh($result))->toContain('--privileged', 'chown 1001:123', 'DOCKER_HOST=unix'),
        ],
        'creates the runner group and runs jobs of pull requests' => [
            'job' => ProvisionGithubRunnerJob::class,
            'args' => $execution(5),
            'ssh' => [$ready],
            'http' => [$token, $jit, $group],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows']['github_apps']['changed'][2]['runner_group_id'][1])->toBe(31)->and($ssh($result))->toContain('--runtime=sysbox-runc')->not->toContain('HOOK_JOB_STARTED'),
        ],
        'keeps a job without a matching server in the queue' => ['job' => ProvisionGithubRunnerJob::class, 'args' => $execution(3), 'outcome' => 'done', 'check' => fn (array $result) => expect($result['rows'])->toBe([])],
        'keeps a pull request job in the queue' => ['job' => ProvisionGithubRunnerJob::class, 'args' => $execution(4), 'outcome' => 'done', 'check' => fn (array $result) => expect($result['rows'])->toBe([])],
        'keeps a job in the queue while every server is full' => ['job' => ProvisionGithubRunnerJob::class, 'args' => $execution(1), 'before' => fn () => DB::table('github_runner_configs')->update(['max_runners' => 1]), 'outcome' => 'done', 'check' => fn (array $result) => expect($result['rows'])->toBe([])],
        'does nothing for a running execution' => ['job' => ProvisionGithubRunnerJob::class, 'args' => $execution(11), 'outcome' => 'done', 'check' => fn (array $result) => expect($result['rows'])->toBe([])],
        'does nothing for a deleted execution' => ['job' => ProvisionGithubRunnerJob::class, 'args' => $execution(404), 'outcome' => 'done'],
        'cleans up and tries again when the runner does not start' => [
            'job' => ProvisionGithubRunnerJob::class,
            'args' => $execution(1),
            'ssh' => [['match' => 'docker run -d', 'stderr' => 'no space left on 192.0.2.12', 'exit_code' => 125]],
            'http' => [$token, $jit, ['match' => '/actions/runners/501', 'status' => 204]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($row($result, 1, 'error_message'))->toContain('Attempt 1 of 3 failed')->and($ssh($result))->toContain('docker rm -f -v coolify-runner-waiting')->and($queued($result))->toContain('ProvisionGithubRunnerJob'),
        ],
        'fails after the last attempt' => [
            'job' => ProvisionGithubRunnerJob::class,
            'args' => $execution(1),
            'before' => fn () => DB::table('github_runner_executions')->where('id', 1)->update(['provision_attempts' => 2]),
            'http' => [$token, ['match' => '/generate-jitconfig', 'status' => 422, 'body' => ['message' => 'Name is taken']]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($row($result, 1, 'status'))->toBe('failed')->and($row($result, 1, 'error_message'))->toContain('after 3 attempts: Could not register the runner on GitHub: Name is taken'),
        ],
        'reports a runner group that GitHub refuses' => ['job' => ProvisionGithubRunnerJob::class, 'args' => $execution(5), 'http' => [$token, ['match' => '/actions/runner-groups', 'status' => 403, 'body' => []]], 'outcome' => 'done', 'check' => fn (array $result) => expect($row($result, 5, 'error_message'))->toContain('Could not create a runner group: HTTP 403')],
        'stops when the server went to another instance' => [
            'job' => ProvisionGithubRunnerJob::class,
            'args' => $execution(1),
            'before' => fn () => DB::table('servers')->where('id', 2)->update(['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])]),
            'http' => [$token, $jit],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($row($result, 1, 'status'))->not->toBe('idle'),
        ],

        'removes a runner and cancels its unfinished job' => [
            'job' => CleanupGithubRunnerJob::class,
            'args' => $execution(12),
            'http' => [$token, $job, $cancel, ['match' => '/actions/runners/42', 'status' => 204]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($http($result))->toContain('/actions/runs/900/cancel', '/orgs/acme%20inc/actions/runners/42', 'shop%20%231')->and($queued($result))->toContain('ProvisionGithubRunnerJob')->not->toContain('Deregister'),
        ],
        'does not cancel a job that is completed at GitHub' => ['job' => CleanupGithubRunnerJob::class, 'args' => $execution(12), 'http' => [$token, ['match' => '/actions/jobs/', 'body' => ['status' => 'completed', 'run_id' => 900]], ['match' => '/actions/runners/42', 'status' => 404]], 'outcome' => 'done', 'check' => fn (array $result) => expect($http($result))->not->toContain('/cancel')],
        'removes the runner later when GitHub refuses' => ['job' => CleanupGithubRunnerJob::class, 'args' => $execution(12), 'http' => [$token, $job, ['match' => '/cancel', 'status' => 403, 'body' => ['message' => 'no']], ['match' => '/actions/runners/42', 'status' => 422, 'body' => ['message' => 'busy']]], 'outcome' => 'done', 'check' => fn (array $result) => expect($queued($result))->toContain('DeregisterGithubRunnerJob')],
        'removes a completed runner' => ['job' => CleanupGithubRunnerJob::class, 'args' => $execution(15), 'http' => [$token, ['match' => '/actions/runners/45', 'status' => 204]], 'outcome' => 'done', 'check' => fn (array $result) => expect($http($result))->not->toContain('/actions/jobs')],
        'removes a runner on a server that does not answer' => ['job' => CleanupGithubRunnerJob::class, 'args' => $execution(15), 'ssh' => [['match' => '', 'stderr' => 'denied', 'exit_code' => 1]], 'http' => [$token], 'outcome' => 'done'],
        'never touches a runner of a transferred server' => [
            'job' => CleanupGithubRunnerJob::class,
            'args' => $execution(12),
            'before' => fn () => DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])]),
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['outside'])->toEqual(['ssh' => [], 'http' => []]),
        ],
        'does nothing for a runner that is gone' => ['job' => CleanupGithubRunnerJob::class, 'args' => $execution(404), 'outcome' => 'done', 'check' => fn (array $result) => expect($result['queued'])->toBe([])],

        'deregisters a runner' => ['job' => DeregisterGithubRunnerJob::class, 'args' => ['githubAppId' => 1, 'runnerId' => 9], 'http' => [$token, ['match' => '/actions/runners/9', 'status' => 204]], 'outcome' => 'done', 'check' => fn (array $result) => expect($http($result))->toContain('DELETE')],
        'tries again to deregister a runner with a job' => ['job' => DeregisterGithubRunnerJob::class, 'args' => ['githubAppId' => 1, 'runnerId' => 9], 'http' => [$token, ['match' => '/actions/runners/9', 'status' => 422, 'body' => ['message' => 'busy']]], 'outcome' => 'retried', 'check' => fn (array $result) => expect($result['retry after'])->toBe(60)],
        'tries again without an organization' => ['job' => DeregisterGithubRunnerJob::class, 'args' => ['githubAppId' => 3, 'runnerId' => 9], 'outcome' => 'retried'],
        'ignores a GitHub App that is gone' => ['job' => DeregisterGithubRunnerJob::class, 'args' => ['githubAppId' => 404, 'runnerId' => 9], 'outcome' => 'done'],

        'queues a check for each runner server and ends late jobs' => [
            'job' => ReconcileGithubRunnersJob::class,
            'outcome' => 'done',
            'check' => fn (array $result) => expect($queued($result))->toContain('ReconcileGithubRunnersJob', 'DeregisterGithubRunnerJob', 'ProvisionGithubRunnerJob')->and($result['rows']['github_runner_executions']['removed'])->toBe([17])->and($row($result, 2, 'status'))->toBe('timed_out'),
        ],
        'compares the executions with the containers of a server' => [
            'job' => ReconcileGithubRunnersJob::class,
            'args' => ['serverId' => 1],
            'ssh' => [$containers],
            'outcome' => 'done',
            'check' => function (array $result) use ($ssh, $row) {
                expect($row($result, 11, 'status'))->toBe('cancelled')->and($row($result, 12, 'status'))->toBe('failed')->and($row($result, 13, 'status'))->toBe('timed_out')->and($row($result, 14, 'status'))->toBe('failed')
                    ->and($ssh($result))->toContain('rm -f -v coolify-runner-orphan1', 'rm -f -v coolify-runner-orphan2')->not->toContain('rm -f -v coolify-runner-foreign')->not->toContain('rm -f -v coolify-runner-runnerelsewhere');
            },
        ],
        'does nothing when the list of containers fails' => ['job' => ReconcileGithubRunnersJob::class, 'args' => ['serverId' => 1], 'ssh' => [['match' => 'docker ps', 'stderr' => 'down', 'exit_code' => 1]], 'outcome' => 'done', 'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('github_runner_executions')],
        'skips a runner server that is not usable' => ['job' => ReconcileGithubRunnersJob::class, 'args' => ['serverId' => 3], 'outcome' => 'done', 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])],
    ],
];
