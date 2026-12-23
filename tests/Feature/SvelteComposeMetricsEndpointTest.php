<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;

/*
 * The metrics data endpoint of the Svelte Metrics section (Sections\MetricsSection::data()) for a Docker Compose
 * application: one running container of the application, chosen by the client or else the first one.
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->travelTo(now()->setDateTime(2026, 1, 1, 12, 5, 0));
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0]);
    config(['constants.ssh.mux_enabled' => false]);

    $user = User::factory()->create();
    $team = Team::factory()->create();
    $user->teams()->attach($team, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $team]);

    $server = Server::factory()->create([
        'team_id' => $team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id,
    ]);
    $server->settings->forceFill([
        'is_reachable' => true, 'is_usable' => true, 'force_disabled' => false,
        'is_metrics_enabled' => true, 'sentinel_token' => 'test-sentinel-token',
    ])->saveQuietly();
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $this->application = Application::factory()->create([
        'environment_id' => Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $team->id])->id])->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockercompose',
        'status' => 'running:healthy',
    ]);
    $this->runningServices = ['web' => 'running', 'api' => 'running', 'migrate' => 'exited'];
    $this->sentinelScripts = collect();
    $application = $this->application;

    fakeRemoteProcesses([
        '*docker ps -a*' => fn () => Process::result(output: collect($this->runningServices)->map(fn (string $state, string $service) => json_encode([
            'ID' => "{$service}-id",
            'Names' => "{$service}-{$application->uuid}-20260101T120000",
            'Labels' => "coolify.applicationUuid={$application->uuid},coolify.pullRequestId=0,com.docker.compose.service={$service},coolify.name={$service}-{$application->uuid}",
            'State' => $state,
        ]))->implode("\n")),
        '*coolify-sentinel*' => function ($process) {
            $this->sentinelScripts->push((string) $process->input);
            $response = '[{"time":"1700000000000","percent":"12.5","used":10747904}]';

            return Process::result(output: $response."\x1e".$response);
        },
        '*' => fn () => Process::result(),
    ]);
});

function svelteComposeMetricsUrl(Application $application, array $query): string
{
    return route('resource.insights.metrics', ['type' => 'application', 'uuid' => $application->uuid, ...$query]);
}

it('reads the requested running service of a docker compose application', function () {
    $uuid = $this->application->uuid;

    $response = $this->getJson(svelteComposeMetricsUrl($this->application, ['interval' => 5, 'container' => "web-{$uuid}"]))->assertOk();

    expect($response->json('container'))->toBe("web-{$uuid}")
        ->and($response->json('containers'))->toBe([['value' => "api-{$uuid}", 'label' => 'api'], ['value' => "web-{$uuid}", 'label' => 'web']])
        ->and($response->json('cpu'))->toBe([[1700000000000, 12.5]])
        ->and($this->sentinelScripts->sole())->toContain("/api/container/web-{$uuid}/cpu/history");
});

it('reads the first running service instead of a container that is not one of the application', function (string $requested) {
    $uuid = $this->application->uuid;

    $response = $this->getJson(svelteComposeMetricsUrl($this->application, ['interval' => 5, 'container' => $requested]))->assertOk();

    expect($response->json('container'))->toBe("api-{$uuid}")
        ->and($this->sentinelScripts->sole())->toContain("/api/container/api-{$uuid}/cpu/history")
        ->and($this->sentinelScripts->sole())->not->toContain($requested);
})->with([
    'an exited service' => fn () => 'migrate-'.test()->application->uuid,
    'a container of another resource' => 'coolify-db',
]);

it('answers without series while a redeploy has no running containers', function () {
    $this->runningServices = [];

    $response = $this->getJson(svelteComposeMetricsUrl($this->application, ['interval' => 5]))->assertOk();

    expect($response->json())->toBe(['containers' => [], 'container' => null]);
    expect($this->sentinelScripts)->toBeEmpty();
});
