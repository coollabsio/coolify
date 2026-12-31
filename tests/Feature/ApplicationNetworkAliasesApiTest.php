<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $this->token = $this->user->createToken('network-alias-test', ['*'])->plainTextToken;

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockerimage',
        'docker_registry_image_name' => 'nginx',
        'custom_network_aliases' => 'previous',
    ]);
});

test('PATCH saves network aliases for subsequent GET requests', function (?string $aliases, ?string $expected) {
    $url = '/api/v1/applications/'.$this->application->uuid;

    $this->withToken($this->token)->patchJson($url, ['custom_network_aliases' => $aliases])
        ->assertOk()
        ->assertJsonPath('uuid', $this->application->uuid);

    $this->withToken($this->token)->getJson($url)
        ->assertOk()
        ->assertJsonPath('custom_network_aliases', $expected);
})->with([
    'numeric alias' => ['2024', '2024'],
    'zero' => ['0', '0'],
    'mixed aliases' => ['2024,api', '2024,api'],
    'distinct numeric strings' => ['0,00,0, api name ', '0,00,api-name'],
    'scientific notation' => ['1e3', '1e3'],
    'boolean text' => ['true', 'true'],
    'null text' => ['null', 'null'],
    'encoded list' => ['["0","api"]', '0,api'],
    'clear aliases' => [null, null],
]);

test('PATCH requires a token to change network aliases', function () {
    $this->patchJson('/api/v1/applications/'.$this->application->uuid, ['custom_network_aliases' => '2024'])
        ->assertUnauthorized();
});

test('a read-only token cannot change network aliases', function () {
    $token = $this->user->createToken('reader', ['read'])->plainTextToken;

    $this->withToken($token)->patchJson('/api/v1/applications/'.$this->application->uuid, ['custom_network_aliases' => '2024'])
        ->assertForbidden();
});

test('a token for another team cannot change network aliases', function () {
    $otherTeam = Team::factory()->create();
    $otherTeam->members()->attach($this->user->id, ['role' => 'owner']);
    $token = $this->user->createToken('other-team', ['*'], teamId: $otherTeam->id)->plainTextToken;

    $this->withToken($token)->patchJson('/api/v1/applications/'.$this->application->uuid, ['custom_network_aliases' => '2024'])
        ->assertNotFound();
});

test('PATCH rejects a JSON number instead of an alias string', function () {
    $this->withToken($this->token)->patchJson('/api/v1/applications/'.$this->application->uuid, ['custom_network_aliases' => 2024])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('custom_network_aliases');
});
