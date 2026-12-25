<?php

use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    $this->team = Team::factory()->create();
    $user = User::factory()->create();
    $this->team->members()->attach($user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $this->withToken($user->createToken('path-identifier', ['*'])->plainTextToken);
});

it('reads the server of the path when the query or the body names another server', function (string $path, string $field) {
    [$server, $other] = collect(['192.0.2.10', '192.0.2.11'])
        ->map(fn (string $ip) => Server::factory()->create(['team_id' => $this->team->id, 'ip' => $ip]));

    $this->getJson("/api/v1/servers/{$server->uuid}{$path}?uuid={$other->uuid}")
        ->assertOk()
        ->assertJsonPath($field, $server->ip);
})->with([
    'server' => ['', 'ip'],
    'Cloudflare tunnel' => ['/cloudflare-tunnel', 'ip'],
]);

it('reads the project of the path when the query names another project', function () {
    [$project, $other] = Project::factory()->count(2)->create(['team_id' => $this->team->id]);

    $this->getJson("/api/v1/projects/{$project->uuid}?uuid={$other->uuid}")->assertOk()->assertJsonPath('uuid', $project->uuid);
});

it('deletes the environment of the path when the body names another one', function () {
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    [$environment, $other] = Environment::factory()->count(2)->create(['project_id' => $project->id]);

    $this->deleteJson("/api/v1/projects/{$project->uuid}/environments/{$environment->uuid}", ['environment_name_or_uuid' => $other->uuid])->assertOk();

    expect($environment->fresh())->toBeNull()->and($other->fresh())->not->toBeNull();
});
