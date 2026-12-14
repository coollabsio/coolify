<?php

use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::create(['id' => 0, 'is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);

    session(['currentTeam' => $this->team]);

    $this->bearerToken = $this->user->createToken('test-token', ['*'])->plainTextToken;

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = $this->project->environments()->first();
});

test('creating a service with invalid compose YAML returns 422', function () {
    $response = $this->withHeaders(['Authorization' => 'Bearer '.$this->bearerToken])
        ->postJson('/api/v1/services', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'server_uuid' => $this->server->uuid,
            'docker_compose_raw' => base64_encode('not: [valid'),
        ]);

    $response->assertUnprocessable();
    expect($response->json('errors.docker_compose_raw.0'))->toStartWith('Invalid YAML format:');
    expect(Service::count())->toBe(0);
});

test('updating a service with invalid compose YAML returns 422', function () {
    $created = $this->withHeaders(['Authorization' => 'Bearer '.$this->bearerToken])
        ->postJson('/api/v1/services', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'server_uuid' => $this->server->uuid,
            'docker_compose_raw' => base64_encode("services:\n  app:\n    image: nginx:alpine\n"),
        ])->assertCreated();

    $response = $this->withHeaders(['Authorization' => 'Bearer '.$this->bearerToken])
        ->patchJson('/api/v1/services/'.$created->json('uuid'), [
            'docker_compose_raw' => base64_encode('not: [valid'),
        ]);

    $response->assertUnprocessable();
    expect($response->json('errors.docker_compose_raw.0'))->toStartWith('Invalid YAML format:');
    expect(Service::whereUuid($created->json('uuid'))->first()->docker_compose_raw)->toContain('nginx:alpine');
});
