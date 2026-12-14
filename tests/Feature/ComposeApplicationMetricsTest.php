<?php

use App\Enums\ApplicationDeploymentStatus;
use App\Livewire\Project\Shared\Metrics;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Livewire\Features\SupportLockedProperties\CannotUpdateLockedPropertyException;
use Livewire\Livewire;

uses(RefreshDatabase::class);

/**
 * The script that lists the containers of an application on the server.
 */
function composeMetricsDockerPsScript(string $uuid, string $sudo = ''): string
{
    return implode("\n", [
        "{$sudo}docker ps -a --filter 'label=coolify.applicationUuid={$uuid}' --format '{{json .}}'",
        "{$sudo}docker ps -a --filter 'label=coolify.applicationId' --filter 'label=com.docker.compose.project={$uuid}' --format '{{json .}}'",
        "{$sudo}docker ps -a --filter 'label=coolify.applicationId' --filter 'name={$uuid}' --format '{{json .}}'",
    ])."\n";
}

/**
 * The script that reads the CPU and memory history of one container from Sentinel, for the last 5 minutes.
 */
function composeMetricsSentinelScript(string $container, string $sudo = ''): string
{
    $curl = fn (string $type) => "curl -sS --connect-timeout 2 --max-time 3 -H @- \"http://localhost:8888/api/container/{$container}/{$type}/history?from=2026-01-01T12:00:00Z\" <<'COOLIFY_SENTINEL_AUTH'\nAuthorization: Bearer test-sentinel-token\nCOOLIFY_SENTINEL_AUTH";

    return "{$sudo}docker exec -i coolify-sentinel sh -s <<'COOLIFY_SENTINEL_SCRIPT'\n".$curl('cpu')."\nprintf '\\036'\n".$curl('memory')."\nCOOLIFY_SENTINEL_SCRIPT\n";
}

beforeEach(function () {
    $this->travelTo(now()->setDateTime(2026, 1, 1, 12, 5, 0));
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->firstOrCreate(['id' => 0]));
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
        'is_reachable' => true,
        'is_usable' => true,
        'force_disabled' => false,
        'is_metrics_enabled' => true,
        'sentinel_token' => 'test-sentinel-token',
    ])->saveQuietly();
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();

    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockercompose',
        'status' => 'degraded:unhealthy',
    ]);
    $this->runningServices = [];
    $this->remoteScripts = collect();
    $this->fakeComposeServer = function (): void {
        $application = $this->application;
        $record = function ($process): void {
            if (is_string($process->input) && $process->input !== '') {
                $this->remoteScripts->push($process->input);
            }
        };
        fakeRemoteProcesses([
            '*docker ps -a*' => function ($process) use ($application, $record) {
                $record($process);

                return Process::result(output: collect($this->runningServices)->map(fn (string $state, string $service) => json_encode([
                    'ID' => "{$service}-id",
                    'Names' => "{$service}-{$application->uuid}-20260101T120000",
                    'Labels' => "coolify.applicationUuid={$application->uuid},coolify.pullRequestId=0,com.docker.compose.service={$service},coolify.name={$service}-{$application->uuid}",
                    'State' => $state,
                ]))->implode("\n"));
            },
            '*coolify-sentinel*' => function ($process) use ($record) {
                $record($process);
                $response = '[{"time":"1700000000000","percent":"12.5","used":10747904}]';

                return Process::result(output: $response."\x1e".$response);
            },
            '*' => function ($process) use ($record) {
                $record($process);

                return Process::result();
            },
        ]);
    };
});

it('does not query docker while rendering the metrics page', function () {
    $this->runningServices = ['web' => 'running'];
    ($this->fakeComposeServer)();

    Livewire::test(Metrics::class, ['resource' => $this->application])
        ->assertSet('containersLoaded', false)
        ->assertSeeHtml('$wire.loadData()');

    Process::assertNothingRan();
});

it('shows metrics for each running service of a docker compose application', function () {
    $this->runningServices = ['web' => 'running', 'api' => 'running', 'migrate' => 'exited'];
    ($this->fakeComposeServer)();
    $uuid = $this->application->uuid;

    Livewire::test(Metrics::class, ['resource' => $this->application])
        ->call('loadData')
        ->assertSet('containers', ["api-{$uuid}" => 'api', "web-{$uuid}" => 'web'])
        ->assertSet('container', "api-{$uuid}")
        ->assertDontSee('Metrics unavailable')
        ->assertSee('Service')
        ->assertDispatched('refreshChartData-metrics-cpu', ['seriesData' => [[1700000000000, 12.5]]])
        ->assertDispatched('refreshChartData-metrics-memory', ['seriesData' => [[1700000000000, 10.25]]])
        ->set('container', "web-{$uuid}")
        ->call('loadData')
        ->assertSet('container', "web-{$uuid}");

    expect($this->remoteScripts->all())->toBe([
        composeMetricsDockerPsScript($uuid),
        composeMetricsSentinelScript("api-{$uuid}"),
        composeMetricsDockerPsScript($uuid),
        composeMetricsSentinelScript("web-{$uuid}"),
    ]);
});

it('runs the docker commands with sudo on a server with a non-root user', function () {
    $this->application->destination->server->update(['user' => 'ubuntu']);
    $this->runningServices = ['web' => 'running', 'api' => 'running'];
    ($this->fakeComposeServer)();
    $uuid = $this->application->uuid;

    Livewire::test(Metrics::class, ['resource' => $this->application->fresh()])
        ->call('loadData')
        ->assertSet('container', "api-{$uuid}")
        ->assertDispatched('refreshChartData-metrics-cpu', ['seriesData' => [[1700000000000, 12.5]]]);

    expect($this->remoteScripts->all())->toBe([
        composeMetricsDockerPsScript($uuid, 'sudo '),
        composeMetricsSentinelScript("api-{$uuid}", 'sudo '),
    ]);
});

it('reads the only running service of a docker compose application without a selection', function () {
    $this->runningServices = ['web' => 'running'];
    ($this->fakeComposeServer)();
    $uuid = $this->application->uuid;

    Livewire::test(Metrics::class, ['resource' => $this->application])
        ->call('loadData')
        ->assertDispatched('refreshChartData-metrics-cpu', ['seriesData' => [[1700000000000, 12.5]]])
        ->assertDispatched('refreshChartData-metrics-memory', ['seriesData' => [[1700000000000, 10.25]]]);

    expect($this->remoteScripts->all())->toBe([
        composeMetricsDockerPsScript($uuid),
        composeMetricsSentinelScript("web-{$uuid}"),
    ]);
});

it('keeps live refresh and the selected service while a redeploy has no running containers', function () {
    $this->runningServices = ['web' => 'running', 'api' => 'running'];
    ($this->fakeComposeServer)();
    $uuid = $this->application->uuid;

    $component = Livewire::test(Metrics::class, ['resource' => $this->application])
        ->call('loadData')
        ->set('container', "web-{$uuid}")
        ->call('loadData');

    $this->runningServices = [];
    $this->travel(5)->seconds();
    $component->call('pollData')
        ->assertSet('containers', [])
        ->assertSet('container', "web-{$uuid}")
        ->assertSee('No containers of this application are running right now.')
        ->assertDontSee('Container is not running')
        ->assertSeeHtml('wire:poll.5s="pollData"')
        ->assertNotDispatched('refreshChartData-metrics-cpu');

    $this->runningServices = ['web' => 'running', 'api' => 'running'];
    $this->travel(5)->seconds();
    $component->call('pollData')
        ->assertSet('containers', ["api-{$uuid}" => 'api', "web-{$uuid}" => 'web'])
        ->assertSet('container', "web-{$uuid}")
        ->assertDontSee('No containers of this application are running right now.')
        ->assertDispatched('refreshChartData-metrics-cpu', ['seriesData' => [[1700000000000, 12.5]]]);
});

it('only reads metrics of containers that belong to the docker compose application', function () {
    $this->runningServices = ['web' => 'running'];
    ($this->fakeComposeServer)();

    $component = Livewire::test(Metrics::class, ['resource' => $this->application])
        ->set('container', 'coolify-db')
        ->call('loadData')
        ->assertSet('container', "web-{$this->application->uuid}");

    expect($this->remoteScripts->all())->toBe([
        composeMetricsDockerPsScript($this->application->uuid),
        composeMetricsSentinelScript("web-{$this->application->uuid}"),
    ]);
    expect(fn () => $component->set('containers', ['coolify-db' => 'db']))
        ->toThrow(CannotUpdateLockedPropertyException::class);
});

it('does not query the server for a stopped docker compose application', function () {
    $this->runningServices = ['web' => 'running'];
    ($this->fakeComposeServer)();
    $this->application->update(['status' => 'exited']);

    Livewire::test(Metrics::class, ['resource' => $this->application->fresh()])
        ->call('loadData')
        ->call('pollData')
        ->assertNotDispatched('refreshChartData-metrics-cpu')
        ->assertNotDispatched('refreshChartData-metrics-memory');

    Process::assertNothingRan();
});

it('keeps live refresh when a redeploy marks the docker compose application exited', function () {
    $this->runningServices = [];
    ($this->fakeComposeServer)();
    $this->application->update(['status' => 'exited']);
    ApplicationDeploymentQueue::create([
        'application_id' => $this->application->id,
        'deployment_uuid' => 'compose-metrics-redeploy',
        'server_id' => $this->application->destination->server_id,
        'destination_id' => $this->application->destination_id,
        'status' => ApplicationDeploymentStatus::IN_PROGRESS->value,
    ]);

    Livewire::test(Metrics::class, ['resource' => $this->application->fresh()])
        ->assertDontSee('Container is not running')
        ->assertSeeHtml('$wire.loadData()')
        ->assertSeeHtml('wire:poll.5s="pollData"');
});

it('reads metrics of single container resources by their uuid only', function () {
    ($this->fakeComposeServer)();
    $this->application->update(['build_pack' => 'nixpacks', 'status' => 'running:healthy']);
    $database = StandalonePostgresql::create([
        'name' => 'metrics-postgres',
        'image' => 'postgres:15-alpine',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'postgres',
        'status' => 'running:healthy',
        'environment_id' => $this->application->environment_id,
        'destination_id' => $this->application->destination_id,
        'destination_type' => $this->application->destination_type,
    ]);

    $resources = [$this->application->fresh(), $database];
    foreach ($resources as $resource) {
        Livewire::test(Metrics::class, ['resource' => $resource])
            ->set('container', 'coolify-db')
            ->call('loadData');
    }

    expect($this->remoteScripts->all())->toBe(array_map(
        fn ($resource) => composeMetricsSentinelScript($resource->uuid),
        $resources,
    ));
});

it('rejects invalid container names before reading metrics', function () {
    Process::fake();

    expect(fn () => $this->application->prefetchMetrics(['cpu'], 5, "web';id;'"))
        ->toThrow(InvalidArgumentException::class, 'Invalid container name.')
        ->and(fn () => $this->application->getCpuMetrics(5, container: "web';id;'"))
        ->toThrow(InvalidArgumentException::class, 'Invalid container name.');
    Process::assertNothingRan();
});
