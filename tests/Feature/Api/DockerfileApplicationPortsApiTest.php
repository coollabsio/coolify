<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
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

    $this->token = $this->user->createToken('dockerfile-ports-test', ['*'])->plainTextToken;
    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
});

function createDockerfileApplicationPorts(string $dockerfile, array $extra = []): Application
{
    $response = test()->withHeaders(['Authorization' => 'Bearer '.test()->token])
        ->postJson('/api/v1/applications/dockerfile', [
            'project_uuid' => test()->project->uuid,
            'environment_uuid' => test()->environment->uuid,
            'server_uuid' => test()->server->uuid,
            'dockerfile' => base64_encode($dockerfile),
            'autogenerate_domain' => false,
            ...$extra,
        ])
        ->assertCreated();

    return Application::where('uuid', $response->json('uuid'))->firstOrFail();
}

test('uses ports_exposes from the request', function () {
    $application = createDockerfileApplicationPorts("FROM node:22\nEXPOSE 3000\n", ['ports_exposes' => '4000,4001']);

    expect($application->ports_exposes)->toBe('4000,4001');
});

test('uses the first EXPOSE port regardless of instruction case', function (string $dockerfile) {
    $application = createDockerfileApplicationPorts($dockerfile);

    $this->withToken($this->token)
        ->getJson("/api/v1/applications/{$application->uuid}")
        ->assertOk()
        ->assertJsonPath('ports_exposes', '8723');
})->with([
    'uppercase' => "FROM scratch\nEXPOSE 8723\n",
    'lowercase' => "FROM scratch\nexpose 8723\n",
    'mixed case' => "FROM scratch\n  ExPoSe\t8723/tcp 9000\nEXPOSE 8080\n",
]);

test('defaults to port 80 when EXPOSE gives no positive port', function (string $dockerfile) {
    $application = createDockerfileApplicationPorts($dockerfile);

    $this->withToken($this->token)
        ->getJson("/api/v1/applications/{$application->uuid}")
        ->assertOk()
        ->assertJsonPath('ports_exposes', '80');
})->with([
    'no instruction' => "FROM nginx:alpine\n",
    'variable' => "FROM scratch\nexpose \$PORT\n",
    'braced variable' => "FROM scratch\nEXPOSE \${PORT}\n",
    'negative port' => "FROM scratch\nEXPOSE -1\n",
]);
