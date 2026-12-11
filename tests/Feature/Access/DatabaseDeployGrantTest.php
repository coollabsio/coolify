<?php

use App\Actions\Database\StartDatabase;
use App\Actions\Database\StopDatabase;
use App\Livewire\Project\Database\Heading;
use App\Livewire\Project\Shared\Danger;
use App\Livewire\Project\Shared\Destination;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['cache.default' => 'array', 'app.maintenance.store' => 'array']);
    Cache::flush();
    Server::flushIdentityMap();
    Queue::fake();
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = $server->standaloneDockers()->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $project->id]);

    $this->database = StandalonePostgresql::create([
        'name' => 'shop-db',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'shop',
        'image' => 'postgres:17',
        'status' => 'running:healthy',
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
});

/**
 * @param  list<string>  $levels
 */
function databaseDeployGrantMember(Team $team, Environment $environment, array $levels): User
{
    $user = User::factory()->create();
    $team->members()->attach($user->id, [
        'role' => 'member',
        'access' => json_encode([['scope' => 'environment', 'uuid' => $environment->uuid, 'levels' => $levels]]),
    ]);

    return $user;
}

/**
 * A token of the member, limited to the environment of the grant.
 *
 * @param  list<string>  $abilities
 */
function databaseDeployGrantToken(User $user, Team $team, Environment $environment, array $abilities): string
{
    $token = $user->createToken('database-deploy-grant', $abilities, null, $team->id);
    $token->accessToken->forceFill(['scopes' => [['scope' => 'environment', 'uuid' => $environment->uuid]]])->save();

    return $token->plainTextToken;
}

it('lets a member with a deploy grant stop a database through the api', function () {
    $member = databaseDeployGrantMember($this->team, $this->environment, ['deploy']);

    $this->withToken(databaseDeployGrantToken($member, $this->team, $this->environment, ['deploy']))
        ->postJson("/api/v1/databases/{$this->database->uuid}/stop")
        ->assertOk();

    StopDatabase::assertPushed();
});

it('does not let a member with a read grant stop a database through the api', function () {
    $member = databaseDeployGrantMember($this->team, $this->environment, ['read']);

    $this->withToken(databaseDeployGrantToken($member, $this->team, $this->environment, ['read']))
        ->postJson("/api/v1/databases/{$this->database->uuid}/stop")
        ->assertForbidden();

    StopDatabase::assertNotPushed();
});

it('lets a member with a deploy grant stop a database in the ui', function () {
    $member = databaseDeployGrantMember($this->team, $this->environment, ['deploy']);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    Livewire::test(Heading::class, ['database' => $this->database])->call('stop');

    StopDatabase::assertPushed();
});

it('does not let a member with a deploy grant flush a database', function () {
    Process::fake();
    $redis = StandaloneRedis::create([
        'name' => 'cache',
        'image' => 'redis:7',
        'redis_password' => 'secret',
        'status' => 'running:healthy',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->database->destination_id,
        'destination_type' => $this->database->destination_type,
    ]);
    $member = databaseDeployGrantMember($this->team, $this->environment, ['deploy']);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    Livewire::test(Danger::class, ['resource' => $redis])
        ->call('flush', 'password')
        ->assertReturned(false);

    Process::assertNothingRan();
});

it('does not start a service database through the deploy endpoint', function () {
    $service = Service::factory()->create([
        'environment_id' => $this->environment->id,
        'server_id' => $this->database->destination->server_id,
        'destination_id' => $this->database->destination_id,
        'destination_type' => $this->database->destination_type,
        'docker_compose_raw' => "services:\n  postgres:\n    image: postgres:17-alpine\n",
    ]);
    $serviceDatabase = ServiceDatabase::create(['name' => 'postgres', 'service_id' => $service->id, 'image' => 'postgres:17-alpine']);
    $member = databaseDeployGrantMember($this->team, $this->environment, ['deploy']);

    $this->withToken(databaseDeployGrantToken($member, $this->team, $this->environment, ['deploy']))
        ->postJson('/api/v1/deploy', ['uuid' => $serviceDatabase->uuid])
        ->assertOk()
        ->assertJsonPath('deployments.0.message', 'Unauthorized to start this database.');

    StartDatabase::assertNotPushed();
});

it('does not stop or redeploy a database through the application destination actions', function (string $method, array $arguments) {
    $member = databaseDeployGrantMember($this->team, $this->environment, ['deploy']);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    Livewire::test(Destination::class, ['resource' => $this->database])
        ->call($method, ...$arguments)
        ->assertNotFound();

    StopDatabase::assertNotPushed();
})->with([
    'stop' => ['stop', [1]],
    'redeploy' => ['redeploy', [1, 1]],
]);
