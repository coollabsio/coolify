<?php

use App\Models\Application;
use App\Models\AuditEvent;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user, ['role' => 'owner']);
    session(['currentTeam' => $team]);
    $this->token = $user->createToken('test', ['*'])->plainTextToken;

    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->sole();
    $placement = [
        'environment_id' => Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $team->id])->id])->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ];
    $this->create = fn (string $type) => match ($type) {
        'applications' => Application::factory()->create($placement),
        'services' => Service::factory()->create([...$placement, 'server_id' => $server->id]),
        'databases' => StandalonePostgresql::create([...$placement, 'name' => 'db', 'image' => 'postgres:17-alpine', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'postgres']),
    };
});

test('a refused bulk update changes no variable', function (string $type, array $refused) {
    $resource = ($this->create)($type);
    $owner = ['resourceable_type' => $resource->getMorphClass(), 'resourceable_id' => $resource->id];
    EnvironmentVariable::create([...$owner, 'key' => 'EXISTING', 'value' => 'old']);
    EnvironmentVariable::create([...$owner, 'key' => 'REQUIRED', 'value' => 'set', 'is_required' => true]);
    $variables = fn () => EnvironmentVariable::query()->where($owner)->orderBy('id')->get()->map(fn ($variable) => [$variable->key, $variable->value, $variable->is_preview])->all();
    $before = $variables();
    $events = AuditEvent::query()->count();
    $url = "/api/v1/{$type}/{$resource->uuid}/envs/bulk";
    $accepted = [['key' => 'EXISTING', 'value' => 'new'], ['key' => 'CREATED', 'value' => 'x']];

    $this->withToken($this->token)->patchJson($url, ['data' => [...$accepted, $refused]])
        ->assertStatus(422)->assertJsonPath('message', 'Validation failed.');

    expect($variables())->toBe($before)->and(AuditEvent::query()->count())->toBe($events);

    $this->withToken($this->token)->patchJson($url, ['data' => $accepted])->assertStatus(201)->assertJsonCount(2);
    expect($variables())->toContain(['EXISTING', 'new', false], ['CREATED', 'x', false]);
})->with(['applications', 'services', 'databases'])->with([
    'invalid key' => [['key' => '1A', 'value' => 'x']],
    'empty required value' => [['key' => 'REQUIRED', 'value' => '']],
]);
