<?php

use App\Actions\Node\MoveV4ResourceToCluster;
use App\Jobs\MoveV4ResourceToClusterJob;
use App\Livewire\Project\Shared\MoveToCluster;
use App\Models\ClusterMove;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use App\Services\ClusterMove\ClusterMoveCoverage;
use App\Services\ClusterMove\ClusterMoveMapper;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Schema;
use Illuminate\Validation\ValidationException;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    Queue::fake();
    setNodesEnabled(true);
    Server::flushIdentityMap();
    Http::preventStrayRequests();
    Http::fake(['*' => Http::response(null, 503)]);
    $this->owner = User::factory()->create();
    $this->team = $this->owner->teams()->firstOrFail();
    Cache::flush();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $key = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $key->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $this->database = StandalonePostgresql::create([
        'name' => 'pg',
        'image' => 'postgres:16-alpine',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'postgres',
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->cluster = NodeCluster::factory()->create([
        'team_id' => $this->team->id,
        'created_by_user_id' => $this->owner->id,
        'network_status' => 'active',
    ]);
    $this->node = Node::factory()->create([
        'team_id' => $this->team->id,
        'node_cluster_id' => $this->cluster->id,
        'private_key_id' => $key->id,
        'is_usable' => true,
        'is_reachable' => true,
        'network_applied_revision' => 1,
        'metadata' => ['cpu_usage_percent' => 10, 'memory_bytes' => 1_000, 'memory_used_bytes' => 100, 'disk_total_bytes' => 1_000, 'disk_available_bytes' => 900, 'collected_at' => now()->toIso8601String()],
    ]);
});

it('has a move decision for every column of v4 applications and databases', function () {
    $tables = ['applications', 'application_settings', 'services', 'service_applications', 'service_databases', ...array_map(
        fn (string $class): string => (new $class)->getTable(),
        array_keys(ClusterMoveMapper::DATABASE_TYPES),
    )];
    $missing = [];
    foreach ($tables as $table) {
        foreach (Schema::getColumnListing($table) as $column) {
            if (ClusterMoveCoverage::decision($table, $column) === null) {
                $missing[] = "{$table}.{$column}";
            }
        }
    }

    expect($missing)->toBe([]);
});

it('lists only the lost settings that differ from the default', function () {
    expect(ClusterMoveCoverage::lostSettings('applications', ['max_restart_count' => 0, 'limits_cpu_shares' => 1024, 'is_maintenance_enabled' => false]))->toBe([])
        ->and(ClusterMoveCoverage::lostSettings('applications', ['max_restart_count' => 5, 'limits_cpu_shares' => 512]))->toBe(['CPU shares', 'Restart limit']);
});

it('refuses a read-only member of the team', function () {
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, ['role' => 'member']);

    MoveV4ResourceToCluster::check($this->database, $this->cluster, $this->environment, null, $member);
})->throws(AuthorizationException::class);

it('refuses a cluster and an environment of another team', function () {
    $other = Team::factory()->create();
    $other->members()->attach($this->owner->id, ['role' => 'owner']);
    $otherCluster = NodeCluster::factory()->create(['team_id' => $other->id, 'created_by_user_id' => $this->owner->id, 'network_status' => 'active']);
    $otherEnvironment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $other->id])->id]);

    expect(MoveV4ResourceToCluster::check($this->database, $otherCluster, $this->environment, null, $this->owner))
        ->toBe(['The cluster does not belong to the team of this resource.'])
        ->and(fn () => MoveV4ResourceToCluster::check($this->database, $this->cluster, $otherEnvironment, null, $this->owner))
        ->toThrow(ValidationException::class);
});

it('allows the owner to move a database with a volume only to a Node with volume import', function () {
    $reasons = MoveV4ResourceToCluster::check($this->database, $this->cluster, $this->environment, null, $this->owner);

    expect($reasons)->toHaveCount(1)
        ->and($reasons[0])->toContain('volume.import.v1');
});

it('creates the stopped cluster database with copied variables and starts the move job', function () {
    $this->node->forceFill(['sentinel_capabilities' => [ClusterMoveMapper::VOLUME_IMPORT]])->save();
    $this->database->environment_variables()->create(['key' => 'EXTRA', 'value' => 'kept', 'is_preview' => false]);

    $move = MoveV4ResourceToCluster::run($this->database, $this->cluster, $this->environment, null, $this->owner);

    $variable = $move->workload->environment_variables()->where('key', 'EXTRA')->sole();
    expect($move->status)->toBe(ClusterMove::RUNNING)
        ->and($move->workload->environment_id)->toBe($this->environment->id)
        ->and($variable->value)->toBe('kept')
        ->and($variable->uuid)->not->toBeEmpty();
    Queue::assertPushed(MoveV4ResourceToClusterJob::class, fn (MoveV4ResourceToClusterJob $job): bool => $job->moveId === $move->id);
});

function moveApiHeaders(User $user, Team $team, array $abilities): array
{
    return ['Authorization' => 'Bearer '.$user->createToken('move-test', $abilities, teamId: $team->id)->plainTextToken];
}

it('checks a move through the API without changing anything', function () {
    $this->withHeaders(moveApiHeaders($this->owner, $this->team, ['write', 'deploy', 'delete']))
        ->postJson("/api/v1/databases/{$this->database->uuid}/move-to-cluster", ['cluster_uuid' => $this->cluster->uuid, 'check_only' => true])
        ->assertOk()
        ->assertJson(['can_move' => false])
        ->assertJsonPath('reasons.0', fn (string $reason): bool => str_contains($reason, 'volume.import.v1'));

    expect(ClusterMove::query()->count())->toBe(0);
});

it('refuses an API move to a cluster of another team and without the delete ability', function () {
    $other = Team::factory()->create();
    $other->members()->attach($this->owner->id, ['role' => 'owner']);
    $otherCluster = NodeCluster::factory()->create(['team_id' => $other->id, 'created_by_user_id' => $this->owner->id, 'network_status' => 'active']);

    $this->withHeaders(moveApiHeaders($this->owner, $this->team, ['write', 'deploy', 'delete']))
        ->postJson("/api/v1/databases/{$this->database->uuid}/move-to-cluster", ['cluster_uuid' => $otherCluster->uuid])
        ->assertNotFound();
    app('auth')->forgetGuards();
    $this->withHeaders(moveApiHeaders($this->owner, $this->team, ['write', 'deploy']))
        ->postJson("/api/v1/databases/{$this->database->uuid}/move-to-cluster", ['cluster_uuid' => $this->cluster->uuid])
        ->assertForbidden();
    app('auth')->forgetGuards();
    $this->withHeaders(moveApiHeaders($this->owner, $other, ['write', 'deploy', 'delete']))
        ->postJson("/api/v1/databases/{$this->database->uuid}/move-to-cluster", ['cluster_uuid' => $otherCluster->uuid])
        ->assertNotFound();

    expect(ClusterMove::query()->count())->toBe(0);
});

it('shows the reasons of the check in the Move to cluster section, and hides the section from a member', function () {
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);
    Livewire::test(MoveToCluster::class, ['resource' => $this->database])
        ->assertSee('Move to cluster')
        ->call('check')
        ->assertSee('volume.import.v1');

    $member = User::factory()->create();
    $this->team->members()->attach($member->id, ['role' => 'member']);
    $this->actingAs($member);
    Livewire::test(MoveToCluster::class, ['resource' => $this->database])->assertForbidden();
});
