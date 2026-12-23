<?php

use App\Actions\Proxy\SaveProxyConfiguration;
use App\Actions\Server\StartLogDrain;
use App\Enums\GithubRunnerStatus;
use App\Enums\LogDrainType;
use App\Enums\ProxyTypes;
use App\Models\GithubApp;
use App\Models\GithubRunnerExecution;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;

/*
 * The server settings of the Svelte UI that came with next: the Sentinel log archive and pull mode fields, the
 * search and paging of the runner history, the log drain destinations, the proxy status for unknown hosts and its
 * configuration history, and the post quantum readiness check. The endpoints call the actions that Livewire uses.
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0]);
    config()->set('app.maintenance.store', 'array');
    Process::fake();
    Queue::fake();

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner->id, ['role' => 'owner']);
    $privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => $privateKey->id,
        'proxy' => ['type' => ProxyTypes::TRAEFIK->value, 'status' => 'running'],
    ]);
    $this->server->settings->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    $this->server->refresh();
    $this->path = "/server/{$this->server->uuid}";

    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);
});

afterEach(function () {
    Server::flushIdentityMap();
});

it('saves the container log archive limits and the pull mode from the Sentinel page', function () {
    $settings = $this->server->settings;

    $this->postJson("{$this->path}/sentinel/save", [
        'sentinelToken' => $settings->sentinel_token,
        'sentinelCustomUrl' => 'https://coolify.example.com',
        'isSentinelDebugEnabled' => false,
        'isContainerLogArchiveEnabled' => true,
        'logArchiveMaxFileMb' => 25,
        'logArchiveMaxTotalMb' => 4096,
        'logArchiveRetentionDays' => 30,
        'isSentinelPullEnabled' => true,
    ])->assertOk()
        ->assertJsonPath('form.logArchiveMaxTotalMb', 4096)
        ->assertJsonPath('form.isSentinelPullEnabled', true);

    $settings->refresh();
    expect($settings->log_archive_max_file_mb)->toBe(25)
        ->and($settings->log_archive_max_total_mb)->toBe(4096)
        ->and($settings->log_archive_retention_days)->toBe(30)
        ->and((bool) $settings->is_sentinel_pull_enabled)->toBeTrue();
});

it('searches, filters, and pages the runner history', function () {
    $githubApp = GithubApp::create([
        'name' => 'runner-history-app', 'organization' => 'acme', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com',
        'custom_user' => 'git', 'custom_port' => 22, 'app_id' => 4321, 'installation_id' => 4322, 'webhook_secret' => 'secret',
        'private_key_id' => $this->server->private_key_id, 'team_id' => $this->team->id, 'is_system_wide' => false,
    ]);
    $execution = fn (int $job, string $repository, GithubRunnerStatus $status) => GithubRunnerExecution::create([
        'github_app_id' => $githubApp->id, 'server_id' => $this->server->id, 'trigger_workflow_job_id' => $job,
        'repository_full_name' => $repository, 'status' => $status,
    ]);
    $execution(1, 'acme/shop', GithubRunnerStatus::Completed);
    $execution(2, 'acme/shop', GithubRunnerStatus::Failed);
    $execution(3, 'acme/shop', GithubRunnerStatus::Completed);
    $execution(4, 'acme/blog', GithubRunnerStatus::Completed);

    $response = $this->postJson("{$this->path}/github-runners/executions", ['search' => 'SHOP', 'status' => 'completed', 'perPage' => 1, 'page' => 2])
        ->assertOk();

    expect($response->json('executions.total'))->toBe(2)
        ->and($response->json('executions.lastPage'))->toBe(2)
        ->and($response->json('executions.page'))->toBe(2)
        ->and(collect($response->json('executions.rows'))->pluck('repository')->all())->toBe(['acme/shop'])
        ->and(collect($response->json('executions.rows'))->pluck('id')->all())->toBe([1]);
});

it('enables a log drain destination with its own fields', function () {
    StartLogDrain::mock()->shouldReceive('handle')->andReturn('ok');

    $this->post("{$this->path}/log-drains/instant", [
        'type' => 'newrelic',
        'selectedLogDrainType' => 'newrelic',
        'logDrainConfig' => ['newrelic' => ['license_key' => 'abc123', 'base_uri' => 'https://log-api.newrelic.com']],
    ])->assertOk();

    $settings = $this->server->settings->fresh();
    expect($settings->logdrain_type)->toBe(LogDrainType::NewRelic)
        ->and($settings->logDrainConfig(LogDrainType::NewRelic)['license_key'] ?? null)->toBe('abc123');
});

it('does not enable a log drain destination with missing fields', function () {
    StartLogDrain::mock()->shouldNotReceive('handle');

    $this->post("{$this->path}/log-drains/instant", [
        'type' => 'newrelic',
        'selectedLogDrainType' => 'newrelic',
        'logDrainConfig' => ['newrelic' => ['license_key' => '', 'base_uri' => 'https://log-api.newrelic.com']],
    ])->assertOk();

    expect($this->server->settings->fresh()->logdrain_type)->toBeNull();
});

it('saves the status for unknown hosts of the proxy', function () {
    $this->postJson("{$this->path}/proxy/unknown-host-status", ['unknownHostStatus' => 404])
        ->assertOk()
        ->assertJsonPath('toasts.0.0', 'success');

    expect($this->server->refresh()->unknownHostStatus())->toBe(404);
});

it('restores a saved proxy configuration version and compares it with the current one', function () {
    $old = "services:\n  traefik:\n    container_name: coolify-proxy\n    image: traefik:v3.5\n";
    $current = "services:\n  traefik:\n    container_name: coolify-proxy\n    image: traefik:v3.6\n";
    SaveProxyConfiguration::run($this->server, $old, 'ui');
    SaveProxyConfiguration::run($this->server, $current, 'ui');
    $version = $this->server->proxyConfigurationVersions()->get()->last();

    $this->postJson("{$this->path}/proxy/configuration/versions/{$version->uuid}/diff")
        ->assertOk()
        ->assertJsonPath('original', $old)
        ->assertJsonPath('modified', $current);

    $this->postJson("{$this->path}/proxy/configuration/versions/{$version->uuid}/restore")
        ->assertOk()
        ->assertJsonPath('configuration', $old);

    expect($this->server->fresh()->proxy->last_saved_proxy_configuration)->toBe($old)
        ->and($this->server->proxyConfigurationVersions()->first()->source)->toBe('restore');
});

it('does not restore a proxy configuration version of another server', function () {
    $otherServer = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $this->server->private_key_id]);
    SaveProxyConfiguration::run($otherServer, "services:\n  traefik:\n    container_name: coolify-proxy\n    image: traefik:v3.5\n", 'ui');
    $foreign = $otherServer->proxyConfigurationVersions()->first();

    $this->postJson("{$this->path}/proxy/configuration/versions/{$foreign->uuid}/restore")->assertNotFound();
});

it('shows the post quantum readiness of the SSH connection', function (string $keyExchange, bool $isPostQuantum) {
    $this->server->forceFill(['server_metadata' => ['ssh_server_software' => 'OpenSSH_9.9', 'ssh_key_exchange' => $keyExchange]])->save();

    $response = $this->postJson("{$this->path}/security/post-quantum/check", ['onlyWhenUnknown' => true])->assertOk();

    expect($response->json('postQuantum.software'))->toBe('OpenSSH_9.9')
        ->and($response->json('postQuantum.keyExchange.name'))->toBe($keyExchange)
        ->and($response->json('postQuantum.isPostQuantumKeyExchange'))->toBe($isPostQuantum)
        ->and($response->json('toast'))->toBeNull();
    Process::assertNothingRan();
})->with([
    'ML-KEM hybrid' => ['mlkem768x25519-sha256', true],
    'classical' => ['curve25519-sha256', false],
]);
