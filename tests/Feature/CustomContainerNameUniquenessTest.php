<?php

use App\Livewire\Project\Application\Advanced;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    config(['app.maintenance.store' => 'array']);
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->first();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->application = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ]);

    $hiddenEnvironment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id]);
    $this->hidden = Application::factory()->create([
        'environment_id' => $hiddenEnvironment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ]);
    $this->hidden->settings->update(['is_consistent_container_name_enabled' => true, 'custom_internal_name' => 'taken-name']);
});

test('a member cannot give an application the custom container name of an application they cannot see', function (string $method) {
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, [
        'role' => 'member',
        'access' => json_encode([['scope' => 'project', 'uuid' => $this->project->uuid, 'levels' => ['read', 'write']]]),
    ]);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    Livewire::test(Advanced::class, ['application' => $this->application->fresh()])
        ->set('isConsistentContainerNameEnabled', true)
        ->set('customInternalName', 'taken-name')
        ->call($method)
        ->assertNotDispatched('success');

    expect($this->application->settings()->first()->custom_internal_name)->toBeNull();
})->with(['saveCustomName', 'submit', 'instantSave']);

test('the API refuses a custom container name that another application on the server uses', function () {
    $owner = User::factory()->create();
    $this->team->members()->attach($owner->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $token = $owner->createToken('custom-name-uniqueness', ['*'])->plainTextToken;

    $this->withToken($token)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['custom_internal_name' => 'taken-name'])
        ->assertUnprocessable()
        ->assertJsonPath('errors.custom_internal_name.0', 'This custom container name is already in use by another application on this server.');

    expect($this->application->settings()->first()->custom_internal_name)->toBeNull();
});

test('a clone on the same server does not keep the custom container name of its source', function () {
    $owner = User::factory()->create();
    $this->team->members()->attach($owner->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $token = $owner->createToken('custom-name-clone', ['*'])->plainTextToken;

    $uuid = $this->withToken($token)
        ->postJson("/api/v1/applications/{$this->hidden->uuid}/clone", ['destination_uuid' => $this->destination->uuid])
        ->assertCreated()
        ->json('uuid');

    expect(Application::query()->where('uuid', $uuid)->sole()->settings->custom_internal_name)->toBeNull()
        ->and($this->hidden->settings()->first()->custom_internal_name)->toBe('taken-name');
});
