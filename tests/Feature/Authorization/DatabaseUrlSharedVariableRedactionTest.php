<?php

use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\StandaloneRedis;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner, ['role' => 'owner']);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    SharedEnvironmentVariable::create(['type' => 'team', 'key' => 'REDIS_SECRET', 'value' => 'team-redis-secret', 'team_id' => $this->team->id]);

    $this->redis = StandaloneRedis::create([
        'name' => 'cache',
        'redis_password' => 'unused-password',
        'image' => 'redis:7',
        'environment_id' => $project->environments()->firstOrFail()->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->redis->forceFill(['legacy_password_quoting' => false])->saveQuietly();
    $this->redis->environment_variables()->updateOrCreate(['key' => 'REDIS_PASSWORD'], ['value' => '{{team.REDIS_SECRET}}']);

    $this->reader = User::factory()->create();
    $this->team->members()->attach($this->reader, ['role' => 'member', 'access' => json_encode([
        ['scope' => 'resource', 'uuid' => $this->redis->uuid, 'levels' => ['read', 'read:sensitive']],
    ])]);
});

function databaseUrlRedactionToken(User $user, Team $team, ?array $scopes): string
{
    $token = $user->createToken('database-url', ['read', 'read:sensitive'], null, $team->id);
    $token->accessToken->forceFill(['scopes' => $scopes])->save();

    return $token->plainTextToken;
}

it('hides a shared variable password from a reader who cannot read the variable', function () {
    $token = databaseUrlRedactionToken($this->reader, $this->team, [['scope' => 'resource', 'uuid' => $this->redis->uuid]]);

    $body = $this->withToken($token)->getJson("/api/v1/databases/{$this->redis->uuid}")->assertOk()->getContent();

    expect($body)->not->toContain('team-redis-secret');
});

it('shows the connection URL to an owner', function () {
    $this->withToken(databaseUrlRedactionToken($this->owner, $this->team, null))
        ->getJson("/api/v1/databases/{$this->redis->uuid}")
        ->assertOk()
        ->assertJsonPath('internal_db_url', fn (?string $url) => str_contains((string) $url, 'team-redis-secret'));
});
