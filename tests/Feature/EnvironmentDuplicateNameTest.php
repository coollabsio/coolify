<?php

use App\Livewire\Project\EnvironmentEdit;
use App\Livewire\Project\Show;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

// The same message as the 409 of POST and PATCH /api/v1/projects/{uuid}/environments.
const DUPLICATE_ENVIRONMENT_MESSAGE = 'Environment with this name already exists.';

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));

    $this->user = User::factory()->create();
    $this->team = Team::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'owner']);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->staging = Environment::factory()->create(['project_id' => $this->project->id, 'name' => 'staging']);

    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

test('a new environment with the name of an environment of the project shows the duplicate name message', function () {
    $before = $this->project->environments()->count();

    Livewire::test(Show::class, ['project_uuid' => $this->project->uuid])
        ->set('name', 'staging')
        ->call('submit')
        ->assertDispatched('error', DUPLICATE_ENVIRONMENT_MESSAGE)
        ->assertNoRedirect();

    expect($this->project->environments()->count())->toBe($before);
});

test('an environment with the name of an environment of another project can be created', function () {
    $other = Project::factory()->create(['team_id' => $this->team->id]);

    Livewire::test(Show::class, ['project_uuid' => $other->uuid])
        ->set('name', 'staging')
        ->call('submit')
        ->assertNotDispatched('error');

    expect($other->environments()->where('name', 'staging')->exists())->toBeTrue();
});

test('renaming an environment to the name of another environment of the project shows the duplicate name message', function () {
    $preview = Environment::factory()->create(['project_id' => $this->project->id, 'name' => 'preview']);

    Livewire::test(EnvironmentEdit::class, ['project_uuid' => $this->project->uuid, 'environment_uuid' => $preview->uuid])
        ->set('name', 'staging')
        ->call('submit')
        ->assertDispatched('error', DUPLICATE_ENVIRONMENT_MESSAGE);

    expect($preview->fresh()->name)->toBe('preview');
});

test('an environment can be saved with its own name', function () {
    Livewire::test(EnvironmentEdit::class, ['project_uuid' => $this->project->uuid, 'environment_uuid' => $this->staging->uuid])
        ->set('description', 'kept name')
        ->call('submit')
        ->assertNotDispatched('error');

    expect($this->staging->fresh()->description)->toBe('kept name');
});
