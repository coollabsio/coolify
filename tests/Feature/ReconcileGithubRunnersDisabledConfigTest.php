<?php

use App\Enums\GithubRunnerStatus;
use App\Jobs\ReconcileGithubRunnersJob;
use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\GithubRunnerExecution;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    Server::flushIdentityMap();
    Queue::fake();
    Process::fake(['*' => Process::result(output: '')]);

    $this->team = Team::factory()->create();
    $rsaKey = openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
    openssl_pkey_export($rsaKey, $pemKey);
    $privateKey = PrivateKey::create(['name' => 'Runner key', 'private_key' => $pemKey, 'team_id' => $this->team->id]);
    $this->githubApp = GithubApp::create([
        'name' => 'reconcile-disabled-app',
        'organization' => 'acme',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'custom_user' => 'git',
        'custom_port' => 22,
        'app_id' => 2222,
        'installation_id' => 2223,
        'webhook_secret' => 'secret',
        'private_key_id' => $privateKey->id,
        'team_id' => $this->team->id,
        'is_system_wide' => false,
        'runner_group_id' => 7,
    ]);
});

afterEach(function () {
    Server::flushIdentityMap();
});

function reconcileDisabledTestServer(Team $team, GithubApp $githubApp, bool $enabled): Server
{
    $server = Server::factory()->create(['team_id' => $team->id]);
    $server->settings()->update([
        'is_reachable' => true,
        'is_usable' => true,
        'server_role' => 'build',
        'is_build_server' => true,
        'force_disabled' => false,
    ]);
    GithubRunnerConfig::create([
        'server_id' => $server->id,
        'github_app_id' => $githubApp->id,
        'labels' => ['coolify'],
        'max_runners' => 2,
        'docker_mode' => 'dind',
        'is_enabled' => $enabled,
    ]);

    return $server->fresh();
}

/**
 * Runs the scheduled reconcile, then the reconcile of each server that it queued.
 */
function reconcileDisabledTestRun(): void
{
    (new ReconcileGithubRunnersJob)->handle();
    Queue::pushed(ReconcileGithubRunnersJob::class)->each(fn (ReconcileGithubRunnersJob $job) => $job->handle());
}

function reconcileDisabledTestCommandFor(Server $server): Closure
{
    return fn (PendingProcess $process) => str_contains($process->command, $server->ip);
}

it('reconciles a server with enabled runners', function () {
    $server = reconcileDisabledTestServer($this->team, $this->githubApp, enabled: true);

    reconcileDisabledTestRun();

    Process::assertRan(reconcileDisabledTestCommandFor($server));
});

it('does not connect to a server whose runners are disabled and have no active runners left', function () {
    $server = reconcileDisabledTestServer($this->team, $this->githubApp, enabled: false);
    GithubRunnerExecution::create([
        'github_app_id' => $this->githubApp->id,
        'server_id' => $server->id,
        'trigger_workflow_job_id' => 3001,
        'labels' => ['self-hosted', 'coolify'],
        'status' => GithubRunnerStatus::Completed,
    ]);

    reconcileDisabledTestRun();

    Process::assertDidntRun(reconcileDisabledTestCommandFor($server));
});

it('keeps reconciling a disabled server until its running jobs finish', function () {
    $server = reconcileDisabledTestServer($this->team, $this->githubApp, enabled: false);
    $running = GithubRunnerExecution::create([
        'github_app_id' => $this->githubApp->id,
        'server_id' => $server->id,
        'github_runner_config_id' => $server->githubRunnerConfig->id,
        'trigger_workflow_job_id' => 3002,
        'labels' => ['self-hosted', 'coolify'],
        'status' => GithubRunnerStatus::Running,
        'started_at' => now(),
    ]);

    reconcileDisabledTestRun();

    Process::assertRan(reconcileDisabledTestCommandFor($server));
    expect($running->fresh()->status)->toBe(GithubRunnerStatus::Failed);
});

function reconcileDisabledTestExecution(GithubApp $githubApp, Server $server, GithubRunnerStatus $status): GithubRunnerExecution
{
    static $jobId = 4000;

    return GithubRunnerExecution::create([
        'github_app_id' => $githubApp->id,
        'server_id' => $server->id,
        'trigger_workflow_job_id' => ++$jobId,
        'labels' => ['self-hosted', 'coolify'],
        'status' => $status,
    ]);
}

function reconcileDisabledTestSelectedIds(): array
{
    return (new ReconcileGithubRunnersJob)->serversToReconcile()->pluck('id')->all();
}

it('selects servers with enabled runners or occupying executions', function () {
    $enabled = reconcileDisabledTestServer($this->team, $this->githubApp, enabled: true);
    $disabled = reconcileDisabledTestServer($this->team, $this->githubApp, enabled: false);
    $disabledWithFinished = reconcileDisabledTestServer($this->team, $this->githubApp, enabled: false);
    $executionOnly = Server::factory()->create(['team_id' => $this->team->id]);
    $finishedOnly = Server::factory()->create(['team_id' => $this->team->id]);

    foreach ([GithubRunnerStatus::Queued, GithubRunnerStatus::Completed, GithubRunnerStatus::Failed, GithubRunnerStatus::Cancelled, GithubRunnerStatus::TimedOut] as $status) {
        reconcileDisabledTestExecution($this->githubApp, $disabledWithFinished, $status);
        reconcileDisabledTestExecution($this->githubApp, $finishedOnly, $status);
    }
    reconcileDisabledTestExecution($this->githubApp, $executionOnly, GithubRunnerStatus::Provisioning);

    expect(reconcileDisabledTestSelectedIds())->toEqualCanonicalizing([$enabled->id, $executionOnly->id])
        ->not->toContain($disabled->id);
});

it('selects each server once when several conditions match', function () {
    $server = reconcileDisabledTestServer($this->team, $this->githubApp, enabled: true);
    foreach (GithubRunnerStatus::occupying() as $status) {
        reconcileDisabledTestExecution($this->githubApp, $server, $status);
    }

    expect(reconcileDisabledTestSelectedIds())->toBe([$server->id]);
});

it('does not select soft-deleted servers', function () {
    $server = reconcileDisabledTestServer($this->team, $this->githubApp, enabled: true);
    reconcileDisabledTestExecution($this->githubApp, $server, GithubRunnerStatus::Running);
    Server::query()->whereKey($server->id)->update(['deleted_at' => now()]);

    expect(reconcileDisabledTestSelectedIds())->toBe([]);
});

it('follows configuration and execution status changes', function () {
    $server = reconcileDisabledTestServer($this->team, $this->githubApp, enabled: false);
    expect(reconcileDisabledTestSelectedIds())->toBe([]);

    $server->githubRunnerConfig->update(['is_enabled' => true]);
    expect(reconcileDisabledTestSelectedIds())->toBe([$server->id]);

    $server->githubRunnerConfig->update(['is_enabled' => false]);
    $execution = reconcileDisabledTestExecution($this->githubApp, $server, GithubRunnerStatus::Idle);
    expect(reconcileDisabledTestSelectedIds())->toBe([$server->id]);

    $execution->update(['status' => GithubRunnerStatus::Completed]);
    expect(reconcileDisabledTestSelectedIds())->toBe([]);
});

it('keeps queued executions waiting under the configured timeout while every configuration is disabled', function () {
    $server = reconcileDisabledTestServer($this->team, $this->githubApp, enabled: false);
    $server->githubRunnerConfig->update(['capacity_wait_timeout' => 30]);
    $waiting = reconcileDisabledTestExecution($this->githubApp, $server, GithubRunnerStatus::Queued);
    $waiting->update(['queued_at' => now()->subMinutes(5)]);
    $expired = reconcileDisabledTestExecution($this->githubApp, $server, GithubRunnerStatus::Queued);
    $expired->update(['queued_at' => now()->subMinutes(31)]);

    (new ReconcileGithubRunnersJob)->handle();

    expect($waiting->fresh()->status)->toBe(GithubRunnerStatus::Queued)
        ->and($expired->fresh()->status)->toBe(GithubRunnerStatus::TimedOut)
        ->and($expired->fresh()->error_message)->toBe('No runner server had free capacity within 30 minutes.');
});

it('uses the default queue wait for queued executions of an app without configurations', function () {
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $waiting = reconcileDisabledTestExecution($this->githubApp, $server, GithubRunnerStatus::Queued);
    $waiting->update(['queued_at' => now()->subMinutes(59)]);
    $expired = reconcileDisabledTestExecution($this->githubApp, $server, GithubRunnerStatus::Queued);
    $expired->update(['queued_at' => now()->subMinutes(61)]);

    (new ReconcileGithubRunnersJob)->handle();

    expect($waiting->fresh()->status)->toBe(GithubRunnerStatus::Queued)
        ->and($expired->fresh()->status)->toBe(GithubRunnerStatus::TimedOut);
});

it('queues one reconcile for each runner server and times out queued jobs without waiting for any server', function () {
    $silent = reconcileDisabledTestServer($this->team, $this->githubApp, enabled: true);
    $other = reconcileDisabledTestServer(Team::factory()->create(), $this->githubApp, enabled: true);
    $expired = reconcileDisabledTestExecution($this->githubApp, $other, GithubRunnerStatus::Queued);
    $expired->update(['queued_at' => now()->subMinutes(61)]);

    (new ReconcileGithubRunnersJob)->handle();

    Process::assertNothingRan();
    expect($expired->fresh()->status)->toBe(GithubRunnerStatus::TimedOut);
    Queue::assertPushed(ReconcileGithubRunnersJob::class, 2);
    Queue::assertPushed(ReconcileGithubRunnersJob::class, fn (ReconcileGithubRunnersJob $job) => $job->serverId === $silent->id);
    Queue::assertPushed(ReconcileGithubRunnersJob::class, fn (ReconcileGithubRunnersJob $job) => $job->serverId === $other->id);
});

it('lists the runner containers of a server with a time limit and one attempt', function () {
    $server = reconcileDisabledTestServer($this->team, $this->githubApp, enabled: true);
    Process::fake(['*' => Process::result(errorOutput: 'Connection timed out', exitCode: 255)]);

    (new ReconcileGithubRunnersJob($server->id))->handle();

    Process::assertRanTimes(fn (PendingProcess $process) => str_contains(remoteProcessScript($process), 'docker ps'), 1);
    Process::assertRan(fn (PendingProcess $process) => str_contains(remoteProcessScript($process), 'timeout -k 5s 20s docker ps') && $process->timeout <= 30);
});
