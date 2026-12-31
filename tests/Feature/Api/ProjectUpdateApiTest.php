<?php

use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    $this->project = Project::factory()->create([
        'team_id' => $this->team->id,
        'name' => 'Original',
        'description' => 'Before',
    ]);
    $this->url = "/api/v1/projects/{$this->project->uuid}";
});

function projectUpdateToken(User $user, Team $team, array $abilities = ['read', 'write']): string
{
    return $user->createToken('project-update', $abilities, teamId: $team->id)->plainTextToken;
}

it('returns 422 and leaves the project unchanged for an invalid name', function (?string $name) {
    $this->withToken(projectUpdateToken($this->user, $this->team))
        ->patchJson($this->url, ['name' => $name, 'description' => 'After'])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('name');

    $this->getJson($this->url)->assertOk()->assertJson(['name' => 'Original', 'description' => 'Before']);
})->with(['empty' => '', 'whitespace' => " \t ", 'null' => [null], 'too short' => 'ab']);

it('updates the description when the name is omitted', function () {
    $this->withToken(projectUpdateToken($this->user, $this->team))
        ->patchJson($this->url, ['description' => 'After'])
        ->assertCreated();

    $this->getJson($this->url)->assertOk()->assertJson(['name' => 'Original', 'description' => 'After']);
});

it('accepts a three-character project name', function () {
    $this->withToken(projectUpdateToken($this->user, $this->team))
        ->patchJson($this->url, ['name' => 'New'])
        ->assertCreated();

    $this->getJson($this->url)->assertOk()->assertJsonPath('name', 'New');
});

it('returns 401 for a project update without a token', function () {
    $this->patchJson($this->url, ['name' => 'New'])->assertUnauthorized();
});

it('returns 403 for a project update with a read token', function () {
    $this->withToken(projectUpdateToken($this->user, $this->team, ['read']))
        ->patchJson($this->url, ['name' => 'New'])->assertForbidden();
});

it('returns 404 for a project in another team', function () {
    $other = Project::factory()->create(['team_id' => Team::factory()->create()->id]);

    $this->withToken(projectUpdateToken($this->user, $this->team))
        ->patchJson("/api/v1/projects/{$other->uuid}", ['name' => 'New'])->assertNotFound();
});
