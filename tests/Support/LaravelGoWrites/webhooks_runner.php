<?php

use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\GithubRunnerExecution;
use App\Models\PrivateKey;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Webhooks;

$job = fn (mixed $action, array $job = [], array $changes = []): array => $changes + [
    'action' => $action, 'installation' => ['id' => 500], 'repository' => ['id' => 90, 'full_name' => 'acme/shop'],
    'workflow_job' => $job + ['id' => 1000, 'run_id' => 2000, 'name' => 'build', 'workflow_name' => 'CI', 'html_url' => 'https://github.com/acme/shop/actions/runs/2000/job/1000', 'labels' => ['self-hosted', 'Coolify']],
];

return [
    'fixtures' => function (object $f): void {
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
        $key = PrivateKey::create(['name' => 'github', 'team_id' => $f->team->id, 'private_key' => $pem]);
        $f->github = GithubApp::forceCreate([
            'uuid' => 'github-app', 'name' => 'github', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'team_id' => $f->team->id, 'is_public' => false, 'organization' => 'acme',
            'app_id' => 400, 'installation_id' => 500, 'private_key_id' => $key->id, 'webhook_secret' => 'github-app-secret',
        ]);
        $f->config = GithubRunnerConfig::forceCreate(['uuid' => 'runner-config', 'server_id' => $f->server->id, 'github_app_id' => $f->github->id, 'labels' => ['coolify', 'Fast'], 'is_enabled' => true, 'allow_pull_requests' => false, 'max_runners' => 2]);
    },
    'run' => function (object $f, Calls $call) use ($job): void {
        $send = function (array $body) use ($call): void {
            $body = json_encode($body);
            $call('POST', '/webhooks/source/github/events', $body, 200, 'anonymous', ['X-GitHub-Event' => 'workflow_job', 'X-GitHub-Hook-Installation-Target-Id' => '400', 'X-Hub-Signature-256' => 'sha256='.Webhooks::sign($body, 'github-app-secret')]);
        };
        $execution = function (string $status, array $attributes = []) use ($f): GithubRunnerExecution {
            static $count = 0;
            $count++;

            return GithubRunnerExecution::forceCreate($attributes + [
                'uuid' => "runner-$count", 'github_app_id' => $f->github->id, 'github_runner_config_id' => $f->config->id, 'server_id' => $f->server->id, 'trigger_workflow_job_id' => 5000 + $count,
                'status' => $status, 'labels' => ['coolify'], 'is_pull_request' => false, 'runner_name' => "coolify-$count", 'provision_attempts' => 1, 'queued_at' => now(),
            ]);
        };
        $clear = fn () => GithubRunnerExecution::query()->delete();
        Webhooks::reset();

        // Requests that start nothing
        foreach ([['id' => 0], ['id' => null], ['labels' => ['self-hosted']], ['labels' => ['coolify', 'gpu']], ['labels' => []], ['labels' => null]] as $attributes) {
            $send($job('queued', $attributes));
        }
        foreach ([['installation' => ['id' => 501]], ['installation' => null], ['installation' => ['id' => 'x']]] as $changes) {
            $send($job('queued', [], $changes));
        }
        $send($job('waiting'));
        $send($job(null));

        // A queued job. The payload does not tell the event of the workflow run.
        $token = ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'ghs_token', 'expires_at' => '2030-01-01T00:00:00Z']];
        $zen = ['match' => '/zen', 'body' => 'ok', 'headers' => ['Date' => now()->toRfc7231String()]];
        foreach (['push', 'pull_request', 'pull_request_target', null] as $event) {
            $call->outside(http: [$token, $zen, ['match' => '/actions/runs/2000', 'body' => ['event' => $event]]]);
            $send($job('queued'));
            $clear();
        }
        $call->outside(http: [$token, $zen, ['match' => '/actions/runs/2000', 'status' => 500, 'body' => ['message' => 'down']]]);
        $send($job('queued', ['name' => str_repeat('é', 300), 'html_url' => 'https://x/'.str_repeat('a', 300), 'workflow_name' => null]));
        $send($job('queued'));
        $clear();
        $f->config->refresh()->update(['allow_pull_requests' => true]);
        $call->outside();
        $send($job('queued', ['run_id' => 0]));
        $clear();
        $f->config->refresh()->update(['allow_pull_requests' => false, 'is_enabled' => false]);
        $send($job('queued'));
        $f->config->refresh()->update(['is_enabled' => true]);

        // Progress
        foreach (['provisioning', 'idle', 'running', 'queued', 'completed'] as $status) {
            foreach (['in_progress', 'completed'] as $action) {
                $runner = $execution($status);
                $send($job($action, ['id' => $runner->trigger_workflow_job_id, 'runner_name' => $runner->runner_name, 'conclusion' => 'success']));
                $clear();
            }
        }
        // Another job took the runner. The original job gets a new one, unless unknown jobs take runners too often.
        foreach ([['provision_attempts' => 1], ['provision_attempts' => 3], ['is_pull_request' => true], ['labels' => ['gpu']]] as $attributes) {
            $runner = $execution('idle', $attributes);
            $send($job('in_progress', ['runner_name' => $runner->runner_name]));
            $clear();
        }
        foreach (['queued', 'failed', 'idle'] as $status) {
            $runner = $execution('idle', ['provision_attempts' => 3]);
            $execution($status, ['trigger_workflow_job_id' => 1000]);
            $send($job('completed', ['runner_name' => $runner->runner_name, 'conclusion' => 'failure']));
            $clear();
        }
        foreach (['cancelled', 'failure', null] as $conclusion) {
            $runner = $execution('failed', ['completed_at' => now()->subHour()]);
            $send($job('completed', ['runner_name' => $runner->runner_name, 'conclusion' => $conclusion]));
            $clear();
        }
        // The job ended without a runner of Coolify.
        $execution('queued', ['trigger_workflow_job_id' => 1000]);
        $send($job('completed', ['runner_name' => 'GitHub Actions 1']));
        $send($job('completed', ['runner_name' => '']));
    },
];
