<?php

use App\Actions\Database\StopDatabase;
use App\Jobs\ConfigureDnsRecordJob;
use App\Livewire\Destination\New\Docker as NewDestination;
use App\Livewire\Destination\Show as DestinationShow;
use App\Livewire\Project\Database\Heading as DatabaseHeading;
use App\Livewire\Project\Database\Keydb\General as KeydbGeneral;
use App\Livewire\Project\Database\Redis\General as RedisGeneral;
use App\Livewire\Project\New\DockerCompose;
use App\Livewire\Project\Service\StackForm;
use App\Models\DnsProviderZone;
use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Models\Team;
use App\Models\User;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->withoutVite();
    config([
        'cache.default' => 'array',
        'session.driver' => 'array',
        'queue.default' => 'sync',
        'app.maintenance.store' => 'array',
        'app.maintenance.driver' => 'file',
        'constants.ssh.mux_enabled' => false,
    ]);
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0, 'is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner, ['role' => 'owner']);
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
        'ip' => '203.0.113.10',
    ]);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $this->destination = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
});

function parHManagedLink(Environment $environment): EnvironmentConfigLink
{
    return EnvironmentConfigLink::factory()->create([
        'environment_id' => $environment->id,
        'mode' => 'git',
        'branch' => 'main',
        'file_path' => 'coolify.json',
    ]);
}

function parHService(Server $server, StandaloneDocker $destination, Environment $environment, string $compose): Service
{
    $service = Service::factory()->create([
        'environment_id' => $environment->id,
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'docker_compose_raw' => $compose,
    ]);
    $service->parse(isNew: true);

    return $service->fresh();
}

function parHDnsZone(Team $team): void
{
    $token = IntegrationToken::factory()->for($team)->create([
        'provider' => 'cloudflare',
        'token' => 'cf-secret-value',
        'capabilities' => ['dns'],
    ]);
    DnsProviderZone::factory()->for($token)->create([
        'provider_zone_id' => 'zone-1',
        'name' => 'example.com',
    ]);
}

test('deleting a swarm destination with resources is refused in both UIs', function () {
    $swarmServer = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => $this->server->private_key_id,
    ]);
    $swarmServer->settings()->update(['is_swarm_manager' => true]);
    $swarm = SwarmDocker::create([
        'name' => 'par-h-swarm',
        'network' => 'par-h-swarm-net',
        'server_id' => $swarmServer->id,
    ]);
    Service::factory()->create([
        'name' => 'par-h-service',
        'environment_id' => $this->environment->id,
        'server_id' => $swarmServer->id,
        'destination_id' => $swarm->id,
        'destination_type' => $swarm->getMorphClass(),
    ]);

    Livewire::test(DestinationShow::class, ['destination_uuid' => $swarm->uuid])
        ->call('delete')
        ->assertDispatched('error');

    expect(SwarmDocker::find($swarm->id))->not->toBeNull();

    $this->deleteJson(route('destination.destroy', ['destination_uuid' => $swarm->uuid]))
        ->assertOk()
        ->assertJsonPath('toast.type', 'error');

    expect(SwarmDocker::find($swarm->id))->not->toBeNull();
});

test('saving the general settings of a managed redis or keydb is refused in both UIs', function (string $type) {
    parHManagedLink($this->environment);
    $database = ManagedResources::whileApplying(function () use ($type) {
        $database = $type === 'redis'
            ? create_standalone_redis($this->environment->id, $this->destination)
            : create_standalone_keydb($this->environment->id, $this->destination);
        $database->forceFill(['config_key' => 'cache'])->save();

        return $database->fresh();
    });
    $general = $type === 'redis' ? RedisGeneral::class : KeydbGeneral::class;
    $parameters = [
        'project_uuid' => $this->project->uuid,
        'environment_uuid' => $this->environment->uuid,
        'database_uuid' => $database->uuid,
    ];

    Livewire::test($general, ['database' => $database->fresh()])
        ->set('name', 'par-h-changed')
        ->call('submit')
        ->assertNotDispatched('success');

    expect($database->fresh()->name)->not->toBe('par-h-changed');

    $this->postJson(route('project.database.general.save', $parameters), [
        'name' => 'par-h-changed-svelte',
    ])->assertForbidden();

    expect($database->fresh()->name)->not->toBe('par-h-changed-svelte');
})->with(['redis', 'keydb']);

test('the livewire database stop passes docker cleanup and keeps the reset restart count default', function (bool $dockerCleanup) {
    $database = create_standalone_redis($this->environment->id, $this->destination)->fresh();
    StopDatabase::shouldRun()->once()->withArgs(function ($passedDatabase, $passedDockerCleanup = true, $passedResetRestartCount = true) use ($database, $dockerCleanup) {
        return $passedDatabase->is($database)
            && $passedDockerCleanup === $dockerCleanup
            && $passedResetRestartCount === true;
    });

    Livewire::test(DatabaseHeading::class, ['database' => $database])
        ->set('docker_cleanup', $dockerCleanup)
        ->call('stop')
        ->assertDispatched('info', 'Gracefully stopping database.');
})->with([true, false]);

test('the Livewire Docker Compose creation checks the Compose file with Docker Compose on the server', function () {
    Process::fake(function ($process) {
        if (str_contains(remoteProcessScript($process), '-f - config')) {
            return Process::result(errorOutput: 'validating -: services.app.worker false schema', exitCode: 15);
        }

        return Process::result();
    });
    $routeParams = [
        'project_uuid' => $this->project->uuid,
        'environment_uuid' => $this->environment->uuid,
    ];

    Livewire::withUrlParams(['destination' => $this->destination->uuid])
        ->test(DockerCompose::class, $routeParams)
        ->set('parameters', $routeParams)
        ->set('query', ['destination' => $this->destination->uuid])
        ->set('dockerComposeRaw', "services:\n  app:\n    image: nginx:alpine\n")
        ->call('submit')
        ->assertNoRedirect()
        ->assertDispatched('error');

    expect(Service::query()->where('environment_id', $this->environment->id)->count())->toBe(0);
});

test('the Svelte Docker Compose creation checks the Compose file with Docker Compose on the server', function () {
    Process::fake(function ($process) {
        if (str_contains(remoteProcessScript($process), '-f - config')) {
            return Process::result(errorOutput: 'validating -: services.app.worker false schema', exitCode: 15);
        }

        return Process::result();
    });

    $this->postJson(route('project.resource.create.application', [$this->project->uuid, $this->environment->uuid]), [
        'flow' => 'docker-compose-empty',
        'dockerComposeRaw' => "services:\n  app:\n    image: nginx:alpine\n",
        'destination' => $this->destination->uuid,
    ])->assertStatus(422)
        ->assertJsonPath('toast.type', 'error');

    expect(Service::query()->where('environment_id', $this->environment->id)->count())->toBe(0);
});

test('a Compose edit in the Livewire UI queues automatic DNS records for an added hostname', function () {
    Queue::fake([ConfigureDnsRecordJob::class]);
    Process::fake();
    $this->server->settings()->update(['wildcard_domain' => 'https://example.com']);
    Server::flushIdentityMap();
    parHDnsZone($this->team);
    $service = parHService(
        $this->server,
        $this->destination,
        $this->environment,
        "services:\n  web:\n    image: nginx:alpine\n",
    );
    expect($service->applications()->where('name', 'web')->value('fqdn'))->toBeNull();

    Livewire::test(StackForm::class, ['service' => $service])
        ->set('dockerComposeRaw', "services:\n  web:\n    image: nginx:alpine\n    environment:\n      - SERVICE_FQDN_WEB\n")
        ->call('submit')
        ->assertDispatched('success');

    $web = $service->applications()->where('name', 'web')->firstOrFail();
    $hostname = parse_url((string) $web->fqdn, PHP_URL_HOST);
    expect($hostname)->toEndWith('.example.com');

    Queue::assertPushed(ConfigureDnsRecordJob::class, fn (ConfigureDnsRecordJob $job): bool => $job->hostname === $hostname
        && $job->resourceId === $web->id);
});

test('a Compose edit queues DNS records also when the server does not respond', function () {
    Queue::fake([ConfigureDnsRecordJob::class]);
    Process::fake();
    $this->server->settings()->update(['wildcard_domain' => 'https://example.com']);
    Server::flushIdentityMap();
    parHDnsZone($this->team);
    $service = parHService($this->server, $this->destination, $this->environment, "services:\n  web:\n    image: nginx:alpine\n");
    Process::fake(fn () => Process::result(errorOutput: 'Connection timed out', exitCode: 255));

    Livewire::test(StackForm::class, ['service' => $service])
        ->set('dockerComposeRaw', "services:\n  web:\n    image: nginx:alpine\n    environment:\n      - SERVICE_FQDN_WEB\n")
        ->call('submit');

    $web = $service->applications()->where('name', 'web')->firstOrFail();
    expect(parse_url((string) $web->fqdn, PHP_URL_HOST))->toEndWith('.example.com');
    Queue::assertPushed(ConfigureDnsRecordJob::class, fn (ConfigureDnsRecordJob $job): bool => $job->resourceId === $web->id);
});

test('a Compose edit in the Svelte UI queues automatic DNS records for an added hostname', function () {
    Queue::fake([ConfigureDnsRecordJob::class]);
    Process::fake();
    $this->server->settings()->update(['wildcard_domain' => 'https://example.com']);
    Server::flushIdentityMap();
    parHDnsZone($this->team);
    $service = parHService(
        $this->server,
        $this->destination,
        $this->environment,
        "services:\n  web:\n    image: nginx:alpine\n",
    );

    $this->postJson(route('project.service.configuration.save', [
        'project_uuid' => $this->project->uuid,
        'environment_uuid' => $this->environment->uuid,
        'service_uuid' => $service->uuid,
    ]), [
        'name' => $service->name,
        'description' => $service->description,
        'dockerComposeRaw' => "services:\n  web:\n    image: nginx:alpine\n    environment:\n      - SERVICE_FQDN_WEB\n",
        'connectToDockerNetwork' => false,
    ])->assertOk();

    $web = $service->applications()->where('name', 'web')->firstOrFail();
    $hostname = parse_url((string) $web->fqdn, PHP_URL_HOST);
    expect($hostname)->toEndWith('.example.com');

    Queue::assertPushed(ConfigureDnsRecordJob::class, fn (ConfigureDnsRecordJob $job): bool => $job->hostname === $hostname
        && $job->resourceId === $web->id);
});

test('a new destination cannot use a reserved network in either UI', function (string $network) {
    Process::fake();
    $count = StandaloneDocker::query()->count();

    Livewire::test(NewDestination::class, ['server_id' => (string) $this->server->id])
        ->set('name', 'par-h-destination')
        ->set('network', $network)
        ->call('submit')
        ->assertDispatched('error');

    expect(StandaloneDocker::query()->count())->toBe($count);

    $this->post(route('destination.store'), [
        'serverId' => $this->server->id,
        'name' => 'par-h-destination-svelte',
        'network' => $network,
    ], ['X-Inertia' => 'true'])
        ->assertOk()
        ->assertJsonPath('flash.toast.type', 'error');

    expect(StandaloneDocker::query()->count())->toBe($count);
})->with(['bridge', 'host', 'none', 'Bridge']);

test('a new destination cannot use a network that already exists on the server in either UI', function () {
    Process::fake(fn () => Process::result(output: "bridge\nhost\nnone\ncoolify\npar-h-used-net\n"));
    $count = StandaloneDocker::query()->count();

    Livewire::test(NewDestination::class, ['server_id' => (string) $this->server->id])
        ->set('name', 'par-h-destination')
        ->set('network', 'par-h-used-net')
        ->call('submit')
        ->assertDispatched('error');

    expect(StandaloneDocker::query()->count())->toBe($count);

    $this->post(route('destination.store'), [
        'serverId' => $this->server->id,
        'name' => 'par-h-destination-svelte',
        'network' => 'par-h-used-net',
    ], ['X-Inertia' => 'true'])
        ->assertOk()
        ->assertJsonPath('flash.toast.type', 'error');

    expect(StandaloneDocker::query()->count())->toBe($count);
});

test('a new destination on a free network still works in both UIs', function () {
    Process::fake(fn () => Process::result(output: "bridge\nhost\nnone\ncoolify\n"));
    $count = StandaloneDocker::query()->count();

    Livewire::test(NewDestination::class, ['server_id' => (string) $this->server->id])
        ->set('name', 'par-h-destination')
        ->set('network', 'par-h-new-net')
        ->call('submit')
        ->assertRedirect();

    expect(StandaloneDocker::query()->count())->toBe($count + 1);

    $this->post(route('destination.store'), [
        'serverId' => $this->server->id,
        'name' => 'par-h-destination-svelte',
        'network' => 'par-h-new-net-svelte',
    ])->assertRedirect();

    expect(StandaloneDocker::query()->count())->toBe($count + 2);
});
