<?php

use App\Actions\Database\StopDatabase;
use App\Actions\Server\CleanupDocker;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use App\Support\Actions\UniqueUntilProcessingJobDecorator;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

it('follows the Docker cleanup choice of the Svelte stop dialog and always resets the restart count', function (bool $cleanup) {
    Queue::fake();
    fakeRemoteProcesses([]);
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));
    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);
    $server = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id]);
    $server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $database = StandalonePostgresql::create([
        'name' => 'stop-choice',
        'image' => 'postgres:16-alpine',
        'postgres_password' => 'password',
        'status' => 'running:healthy',
        'environment_id' => Project::factory()->create(['team_id' => $team->id])->environments()->firstOrFail()->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $database->forceFill(['restart_count' => 3])->save();

    $this->actingAs($user)->withSession(['currentTeam' => $team])
        ->postJson(route('resource.layout.action', ['type' => 'database', 'uuid' => $database->uuid, 'action' => 'stop']), ['docker_cleanup' => $cleanup])
        ->assertOk();

    $arguments = null;
    StopDatabase::assertPushed(function ($action, array $parameters) use (&$arguments): bool {
        $arguments = $parameters;

        return true;
    });
    StopDatabase::run(...$arguments);

    expect($database->fresh()->restart_count)->toBe(0);
    $cleanups = Queue::pushed(UniqueUntilProcessingJobDecorator::class, fn ($job): bool => $job->decorates(CleanupDocker::class));
    expect($cleanups)->toHaveCount($cleanup ? 1 : 0);
})->with(['with cleanup' => true, 'without cleanup' => false]);
