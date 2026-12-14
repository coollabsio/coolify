<?php

use App\Livewire\Project\Shared\ResourceOperations;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

const CLONE_SCOPE_COMPOSE = <<<'YAML'
services:
  web:
    image: nginx:alpine
    environment:
      API_TOKEN: '{{environment.API_TOKEN}}'
YAML;

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));
    config(['constants.ssh.mux_enabled' => false]);
    Bus::fake();
    Queue::fake();
    Process::fake(['*' => Process::result(output: '')]);

    $this->owner = User::factory()->create();
    $this->team = Team::factory()->create();
    $this->owner->teams()->attach($this->team, ['role' => 'owner']);

    $server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id]);
    $server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $this->destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $this->production = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id]);
    $this->staging = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id]);
    foreach ([[$this->production, 'production-token'], [$this->staging, 'staging-token']] as [$environment, $value]) {
        SharedEnvironmentVariable::create(['type' => 'environment', 'key' => 'API_TOKEN', 'value' => $value, 'team_id' => $this->team->id, 'project_id' => $environment->project_id, 'environment_id' => $environment->id]);
    }

    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);
});

test('a service cloned into another environment resolves the shared variables of that environment', function () {
    $service = Service::factory()->create([
        'docker_compose_raw' => CLONE_SCOPE_COMPOSE,
        'environment_id' => $this->production->id,
        'server_id' => $this->destination->server_id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ]);
    $service->parse();

    Livewire::test(ResourceOperations::class, ['resource' => $service])
        ->call('cloneTo', $this->destination->uuid, $this->staging->id)
        ->assertHasNoErrors();

    $clone = Service::query()->where('environment_id', $this->staging->id)->sole();
    expect($clone->docker_compose)->toContain('staging-token')->not->toContain('production-token');
});

test('an application cloned into another environment resolves the shared variables of that environment', function () {
    $application = Application::factory()->create([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => CLONE_SCOPE_COMPOSE,
        'environment_id' => $this->production->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ]);
    $application->parse();

    Livewire::test(ResourceOperations::class, ['resource' => $application])
        ->call('cloneTo', $this->destination->uuid, $this->staging->id)
        ->assertHasNoErrors();

    $clone = Application::query()->where('environment_id', $this->staging->id)->sole();
    expect((string) $clone->docker_compose)->not->toContain('production-token');
});
