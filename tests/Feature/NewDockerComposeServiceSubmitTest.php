<?php

use App\Jobs\ConfigureDnsRecordJob;
use App\Livewire\Project\New\DockerCompose;
use App\Models\DnsProviderZone;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));

    $user = User::factory()->create();
    $team = Team::factory()->create();
    $user->teams()->attach($team, ['role' => 'owner']);

    $this->team = $team;
    $this->server = $server = Server::factory()->create(['team_id' => $team->id]);
    $project = Project::factory()->create(['team_id' => $team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $project->id]);
    $this->destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $this->routeParams = [
        'project_uuid' => $project->uuid,
        'environment_uuid' => $this->environment->uuid,
    ];

    $this->actingAs($user);
    session(['currentTeam' => $team]);
});

function newDockerComposeComponent(): mixed
{
    return Livewire::withUrlParams(['destination' => test()->destination->uuid])
        ->test(DockerCompose::class, test()->routeParams)
        ->set('parameters', test()->routeParams)
        ->set('query', ['destination' => test()->destination->uuid]);
}

test('repeated submits create only one service', function () {
    $component = newDockerComposeComponent()
        ->set('dockerComposeRaw', "services:\n  nginx:\n    image: nginx:alpine\n");

    $component->call('submit')->assertHasNoErrors()->assertRedirect();
    $component->call('submit')->assertHasNoErrors()->assertRedirect();
    $component->call('submit')->assertHasNoErrors()->assertRedirect();

    $services = Service::where('environment_id', $this->environment->id)->get();
    expect($services)->toHaveCount(1)
        ->and($services->first()->applications()->pluck('name')->all())->toBe(['nginx']);
});

test('compose without services creates no service', function (string $compose) {
    newDockerComposeComponent()
        ->set('dockerComposeRaw', $compose)
        ->call('submit')
        ->assertNoRedirect();

    expect(Service::count())->toBe(0);
})->with([
    'no services key' => "volumes:\n  data: {}\n",
    'empty services' => "services: {}\n",
    'services is a list' => "services:\n  - nginx\n",
]);

test('a new service queues dns records for its generated domains when automatic dns is on', function () {
    $this->server->update(['ip' => '203.0.113.10']);
    $this->server->settings->update(['wildcard_domain' => 'https://apps.example.com']);
    Server::flushIdentityMap();
    $token = IntegrationToken::factory()->for($this->team)->create(['provider' => 'cloudflare', 'token' => 'cf-secret-value', 'capabilities' => ['dns']]);
    DnsProviderZone::factory()->for($token)->create(['provider_zone_id' => 'zone-1', 'name' => 'example.com']);

    newDockerComposeComponent()
        ->set('dockerComposeRaw', "services:\n  web:\n    image: nginx:alpine\n    environment:\n      - SERVICE_FQDN_WEB\n")
        ->call('submit')
        ->assertHasNoErrors();

    $hostname = parse_url(Service::query()->sole()->applications()->sole()->fqdn, PHP_URL_HOST);
    expect($hostname)->toEndWith('.apps.example.com');
    Queue::assertPushed(ConfigureDnsRecordJob::class, fn (ConfigureDnsRecordJob $job): bool => $job->hostname === $hostname);
});
