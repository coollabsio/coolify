<?php

use App\Livewire\Project\Database\Dragonfly\StatusInfo as DragonflyStatusInfo;
use App\Livewire\Project\Database\Keydb\StatusInfo as KeydbStatusInfo;
use App\Livewire\Project\Database\Redis\StatusInfo as RedisStatusInfo;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneRedis;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create();
    $this->admin = User::factory()->create();
    $this->team->members()->attach($this->admin, ['role' => 'admin']);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    SharedEnvironmentVariable::create(['type' => 'team', 'key' => 'CACHE_SECRET', 'value' => 'team-cache-secret', 'team_id' => $this->team->id]);
});

/**
 * @param  class-string  $model
 */
function databaseWithSharedPassword(string $model, string $passwordColumn): object
{
    $database = $model::create([
        'name' => 'cache',
        $passwordColumn => 'unused-password',
        'image' => 'redis:7',
        'environment_id' => test()->project->environments()->firstOrFail()->id,
        'destination_id' => test()->destination->id,
        'destination_type' => test()->destination->getMorphClass(),
    ]);
    $database->forceFill(['legacy_password_quoting' => false])->saveQuietly();
    $database->environment_variables()->updateOrCreate(['key' => 'REDIS_PASSWORD'], ['value' => '{{team.CACHE_SECRET}}']);

    return $database->fresh();
}

$databaseTypes = [
    'Redis' => [StandaloneRedis::class, 'redis_password', RedisStatusInfo::class],
    'KeyDB' => [StandaloneKeydb::class, 'keydb_password', KeydbStatusInfo::class],
    'Dragonfly' => [StandaloneDragonfly::class, 'dragonfly_password', DragonflyStatusInfo::class],
];

it('hides the connection URLs from a member with write access who cannot read the shared password', function (string $model, string $passwordColumn, string $component) {
    $database = databaseWithSharedPassword($model, $passwordColumn);
    $member = User::factory()->create();
    $this->team->members()->attach($member, ['role' => 'member', 'access' => json_encode([
        ['scope' => 'resource', 'uuid' => $database->uuid, 'levels' => ['read', 'write']],
    ])]);
    $this->actingAs($member);
    session(['currentTeam' => ['id' => $this->team->id]]);

    Livewire::test($component, ['database' => $database])
        ->assertSet('dbUrl', null)
        ->assertSet('dbUrlPublic', null)
        ->assertDontSee('team-cache-secret');
})->with($databaseTypes);

it('shows the connection URL with the shared password to an admin', function (string $model, string $passwordColumn, string $component) {
    $database = databaseWithSharedPassword($model, $passwordColumn);
    $this->actingAs($this->admin);
    session(['currentTeam' => ['id' => $this->team->id]]);

    Livewire::test($component, ['database' => $database])
        ->assertSet('dbUrl', fn (?string $url): bool => str_contains((string) $url, 'team-cache-secret'));
})->with($databaseTypes);
