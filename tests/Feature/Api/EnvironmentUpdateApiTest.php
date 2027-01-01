<?php

use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    config([
        'cache.default' => 'array',
        'session.driver' => 'array',
        'queue.default' => 'sync',
        'app.maintenance.driver' => 'file',
    ]);

    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(
        ['id' => 0],
        ['is_api_enabled' => true],
    ));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $this->bearerToken = environmentUpdateApiToken($this->user, $this->team, ['*']);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = $this->project->environments()->first()
        ?? Environment::factory()->create(['project_id' => $this->project->id, 'name' => 'production']);
});

function environmentUpdateApiHeaders(string $bearerToken): array
{
    return [
        'Authorization' => 'Bearer '.$bearerToken,
        'Content-Type' => 'application/json',
    ];
}

function environmentUpdateApiToken(User $user, Team $team, array $abilities): string
{
    $plainTextToken = Str::random(40);
    $token = $user->tokens()->create([
        'name' => 'environment-update-api-test-'.Str::random(6),
        'token' => hash('sha256', $plainTextToken),
        'abilities' => $abilities,
        'team_id' => $team->id,
    ]);

    return $token->getKey().'|'.$plainTextToken;
}

test('creating a duplicate environment returns 409 and keeps the original environment', function (string $name) {
    $url = "/api/v1/projects/{$this->project->uuid}/environments";

    $this->withToken($this->bearerToken)->postJson($url, ['name' => $name])
        ->assertConflict()
        ->assertJson(['message' => 'Environment with this name already exists.']);

    $this->getJson($url)->assertOk()->assertJsonCount(1)
        ->assertJsonFragment(['uuid' => $this->environment->uuid, 'name' => 'production']);
})->with(['production', 'Production']);

describe('PATCH /api/v1/projects/{uuid}/environments/{environment_name_or_uuid}', function () {
    test('updates environment name and description by uuid', function () {
        $response = $this->withHeaders(environmentUpdateApiHeaders($this->bearerToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}/environments/{$this->environment->uuid}", [
                'name' => 'staging',
                'description' => 'Staging environment',
            ]);

        $response->assertOk()
            ->assertJson([
                'uuid' => $this->environment->uuid,
                'name' => 'staging',
                'description' => 'Staging environment',
            ]);

        $this->environment->refresh();
        expect($this->environment->name)->toBe('staging')
            ->and($this->environment->description)->toBe('Staging environment');
    });

    test('updates environment by name path segment', function () {
        $response = $this->withHeaders(environmentUpdateApiHeaders($this->bearerToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}/environments/{$this->environment->name}", [
                'description' => 'Updated description only',
            ]);

        $response->assertOk()
            ->assertJson([
                'uuid' => $this->environment->uuid,
                'name' => $this->environment->name,
                'description' => 'Updated description only',
            ]);
    });

    test('requires a write token', function () {
        $readOnlyToken = environmentUpdateApiToken($this->user, $this->team, ['read']);

        $response = $this->withHeaders(environmentUpdateApiHeaders($readOnlyToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}/environments/{$this->environment->uuid}", [
                'name' => 'should-fail',
            ]);

        $response->assertForbidden();
        expect($this->environment->fresh()->name)->toBe($this->environment->name);
    });

    test('rejects update requests from non-admin team members', function () {
        $member = User::factory()->create();
        $this->team->members()->attach($member->id, ['role' => 'member']);
        $memberToken = environmentUpdateApiToken($member, $this->team, ['*']);

        $response = $this->withHeaders(environmentUpdateApiHeaders($memberToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}/environments/{$this->environment->uuid}", [
                'name' => 'member-rename',
            ]);

        $response->assertForbidden();
        expect($this->environment->fresh()->name)->toBe($this->environment->name);
    });

    test('rejects unknown fields', function () {
        $response = $this->withHeaders(environmentUpdateApiHeaders($this->bearerToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}/environments/{$this->environment->uuid}", [
                'name' => 'valid-name',
                'unexpected' => 'value',
            ]);

        $response->assertUnprocessable();
        $response->assertJsonValidationErrors(['unexpected']);
    });

    test('returns 404 for another team project', function () {
        $otherTeam = Team::factory()->create();
        $otherProject = Project::factory()->create(['team_id' => $otherTeam->id]);
        $otherEnvironment = $otherProject->environments()->first()
            ?? Environment::factory()->create(['project_id' => $otherProject->id]);

        $response = $this->withHeaders(environmentUpdateApiHeaders($this->bearerToken))
            ->patchJson("/api/v1/projects/{$otherProject->uuid}/environments/{$otherEnvironment->uuid}", [
                'name' => 'stolen',
            ]);

        $response->assertNotFound();
    });

    test('returns 409 and preserves the environment when a rename conflicts', function (string $name) {
        $this->project->environments()->create(['name' => 'qa-blue']);
        $preview = $this->project->environments()->create(['name' => 'preview', 'description' => 'Original']);

        $this->withToken($this->bearerToken)
            ->patchJson("/api/v1/projects/{$this->project->uuid}/environments/{$preview->uuid}", [
                'name' => $name,
                'description' => 'Changed',
            ])
            ->assertConflict()
            ->assertJson(['message' => 'Environment with this name already exists.']);

        $this->getJson("/api/v1/projects/{$this->project->uuid}/{$preview->uuid}")
            ->assertOk()->assertJson(['name' => 'preview', 'description' => 'Original']);
    })->with(['qa-blue', 'QA-Blue', 'qa/blue']);

    test('rejects an empty or null environment name and leaves the name unchanged', function (?string $name) {
        $originalName = $this->environment->name;

        $response = $this->withHeaders(environmentUpdateApiHeaders($this->bearerToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}/environments/{$this->environment->uuid}", [
                'name' => $name,
                'description' => 'Must not be saved',
            ]);

        $response->assertUnprocessable()
            ->assertJson([
                'message' => 'Validation failed.',
                'errors' => ['name' => ['The name field is required.']],
            ]);

        $this->environment->refresh();
        expect($this->environment->name)->toBe($originalName)
            ->and($this->environment->description)->not->toBe('Must not be saved');
    })->with([
        'empty string' => '',
        'null' => null,
    ]);

    test('returns 404 for missing environment', function () {
        $response = $this->withHeaders(environmentUpdateApiHeaders($this->bearerToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}/environments/missing-env", [
                'name' => 'new-name',
            ]);

        $response->assertNotFound();
    });
});

describe('PATCH /api/v1/projects/{uuid}', function () {
    test('updates only the description when name is left out', function () {
        $originalName = $this->project->name;

        $response = $this->withHeaders(environmentUpdateApiHeaders($this->bearerToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}", [
                'description' => 'Project description only',
            ]);

        $response->assertCreated()
            ->assertJson([
                'uuid' => $this->project->uuid,
                'name' => $originalName,
                'description' => 'Project description only',
            ]);

        $this->project->refresh();
        expect($this->project->name)->toBe($originalName)
            ->and($this->project->description)->toBe('Project description only');
    });

    test('rejects an empty or null project name and leaves the name unchanged', function (?string $name) {
        $originalName = $this->project->name;

        $response = $this->withHeaders(environmentUpdateApiHeaders($this->bearerToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}", [
                'name' => $name,
                'description' => 'Must not be saved',
            ]);

        $response->assertUnprocessable()
            ->assertJson([
                'message' => 'Validation failed.',
                'errors' => ['name' => ['The name field is required.']],
            ]);

        $this->project->refresh();
        expect($this->project->name)->toBe($originalName)
            ->and($this->project->description)->not->toBe('Must not be saved');
    })->with([
        'empty string' => '',
        'null' => null,
    ]);
});
