<?php

use App\Actions\Node\AssignNodeToCluster;
use App\Actions\Node\CreateDeploymentOperation;
use App\Actions\Node\CreateNodeCluster;
use App\Actions\Node\CreateOperation;
use App\Actions\Node\DispatchWorkloadDeployment;
use App\Enums\NodeOperationStatus;
use App\Jobs\DeployNodeWorkloadJob;
use App\Livewire\Node\Activity;
use App\Livewire\Node\Show;
use App\Models\InstanceSettings;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use App\Models\PrivateKey;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    fakeUnreadableImageRegistry();
    InstanceSettings::forceCreate(['id' => 0, 'instance_uuid' => '0c5d1f3e-6a27-4b89-9c1d-2e4f6a8b0c1d']);
    $team = Team::factory()->create();
    $this->key = PrivateKey::factory()->create(['team_id' => $team->id]);
    $this->node = Node::factory()->create(['team_id' => $team->id, 'private_key_id' => $this->key->id]);
    $this->workload = NodeWorkload::factory()->create(['team_id' => $team->id, 'name' => 'Example App']);
    $this->node->workloads()->attach($this->workload);
    $configuration = [
        'command' => ['sleep', '3600'],
        'ports' => [[
            'host_ip' => '127.0.0.1',
            'host_port' => 18080,
            'container_port' => 8080,
            'protocol' => 'tcp',
        ]],
        'restart_policy' => 'unless-stopped',
    ];
    $this->revision = NodeWorkloadRevision::factory()->create([
        'node_workload_id' => $this->workload->id,
        'image' => 'docker.io/library/alpine:latest',
        'configuration' => $configuration,
        'environment' => ['APP_ENV' => 'production'],
        'configuration_hash' => hash('sha256', json_encode($configuration, JSON_THROW_ON_ERROR)),
    ]);
    $this->operation = CreateOperation::run(
        $this->node,
        'workload.deploy.v1',
        "deploy:{$this->node->uuid}:{$this->revision->uuid}",
        $this->workload,
        $this->revision,
        ['revision_uuid' => $this->revision->uuid, 'configuration_hash' => $this->revision->configuration_hash],
    );
    config()->set('constants.flux.internal_url', 'http://flux:7080');
    config()->set('constants.flux.internal_token', 'test-token');
});

it('deploys a revision with the durable operation UUID and refreshes inventory', function () {
    Http::fake(function ($request) {
        if (str_ends_with($request->url(), '/v1/commands/workload.deploy')) {
            return Http::response([
                'command_id' => $this->operation->uuid,
                'observed_at_unix_ms' => 1_700_000_000_000,
                'runtime_id' => 'runtime-123',
                'name' => 'coolify-'.$this->workload->uuid.'-main',
                'image' => $this->revision->image,
            ]);
        }

        return Http::response([
            'command_id' => 'inventory-1',
            'observed_at_unix_ms' => 1_700_000_000_100,
            'containers' => [[
                'runtime_id' => 'runtime-123',
                'name' => 'coolify-'.$this->workload->uuid.'-main',
                'image' => $this->revision->image,
                'state' => 'running',
                'health_status' => null,
                'restart_count' => 0,
                'ports' => [],
                'labels' => [
                    'coolify.managed' => 'true',
                    'coolify.instance' => '0c5d1f3e-6a27-4b89-9c1d-2e4f6a8b0c1d',
                    'coolify.workload' => $this->workload->uuid,
                    'coolify.revision' => $this->revision->uuid,
                    'coolify.component' => 'main',
                ],
            ]],
        ]);
    });

    (new DeployNodeWorkloadJob($this->operation->id))->handle();

    $operation = $this->operation->refresh();
    expect($operation->status)->toBe(NodeOperationStatus::SUCCEEDED)
        ->and($operation->attempt_count)->toBe(1)
        ->and($operation->result['runtime_id'])->toBe('runtime-123')
        ->and($operation->result['verification']['converged'])->toBeTrue()
        ->and($operation->result['verification']['runtime_id'])->toBe('runtime-123')
        ->and($this->node->containers()->first()->node_workload_id)->toBe($this->workload->id);
    Http::assertSent(fn ($request) => str_ends_with($request->url(), '/v1/commands/workload.deploy')
        && $request['command_id'] === $operation->uuid
        && $request['environment'] === ['APP_ENV' => 'production']
        && $request['pull_policy'] === 'missing'
        && $request['labels']['coolify.revision'] === $this->revision->uuid);
});

it('sends the pull policy that the deployment operation requested', function () {
    $this->operation->update(['request' => [...$this->operation->request, 'pull_policy' => 'newer']]);
    Http::fake(['http://flux:7080/v1/commands/workload.deploy' => Http::response([
        'command_id' => $this->operation->uuid,
        'observed_at_unix_ms' => 1,
        'runtime_id' => 'runtime-123',
        'name' => 'coolify-'.$this->workload->uuid.'-main',
        'image' => $this->revision->image,
    ])]);

    DispatchWorkloadDeployment::run($this->operation->refresh());

    Http::assertSent(fn ($request): bool => $request['pull_policy'] === 'newer');
});

it('rejects an unknown pull policy before it creates an operation', function () {
    expect(fn () => CreateDeploymentOperation::run($this->node, $this->revision, null, 'always'))
        ->toThrow(InvalidArgumentException::class, 'The image pull policy is invalid.');
});

it('does not publish host ports from an older revision', function () {
    Http::fake(['*/v1/commands/workload.deploy' => Http::response([
        'command_id' => $this->operation->uuid,
        'observed_at_unix_ms' => 1,
        'runtime_id' => 'runtime-123',
        'name' => 'coolify-'.$this->workload->uuid.'-main',
        'image' => $this->revision->image,
    ])]);

    DispatchWorkloadDeployment::run($this->operation);

    Http::assertSent(fn ($request): bool => $request['ports'] === []);
});

it('encodes an empty environment as a json object', function () {
    $configuration = ['restart_policy' => 'unless-stopped'];
    $this->revision->update([
        'configuration' => $configuration,
        'environment' => null,
        'configuration_hash' => hash('sha256', json_encode($configuration, JSON_THROW_ON_ERROR)),
    ]);
    Http::fake(['*/v1/commands/workload.deploy' => Http::response([
        'command_id' => $this->operation->uuid,
        'observed_at_unix_ms' => 1_700_000_000_000,
        'runtime_id' => 'runtime-123',
        'name' => 'coolify-'.$this->workload->uuid.'-main',
        'image' => $this->revision->image,
    ])]);

    DispatchWorkloadDeployment::run($this->operation);

    Http::assertSent(fn ($request): bool => str_contains($request->body(), '"environment":{}'));
});

it('sends workload resource limits and reservations through Flux', function () {
    $this->revision->update(['configuration' => [
        'restart_policy' => 'unless-stopped',
        'resources' => [
            'cpu_limit' => 2.5,
            'cpu_reservation' => 1.25,
            'memory_limit_bytes' => 1_073_741_824,
            'memory_reservation_bytes' => 536_870_912,
        ],
    ]]);
    Http::fake(['*/v1/commands/workload.deploy' => Http::response([
        'command_id' => $this->operation->uuid,
        'observed_at_unix_ms' => 1_700_000_000_000,
        'runtime_id' => 'runtime-123',
        'name' => 'coolify-'.$this->workload->uuid.'-main',
        'image' => $this->revision->image,
    ])]);

    DispatchWorkloadDeployment::run($this->operation);

    Http::assertSent(fn ($request): bool => $request['cpu_limit'] === 2.5
        && $request['cpu_reservation'] === 1.25
        && $request['memory_limit_bytes'] === 1_073_741_824
        && $request['memory_reservation_bytes'] === 536_870_912);
});

it('deploys a clustered workload with its stable managed network address', function () {
    $cluster = CreateNodeCluster::run($this->node->team, User::factory()->create(), 'Mesh');
    AssignNodeToCluster::run($cluster, $this->node);
    Http::fake(['*/v1/commands/workload.deploy' => Http::response([
        'command_id' => $this->operation->uuid,
        'observed_at_unix_ms' => 1_700_000_000_000,
        'runtime_id' => 'runtime-123',
        'name' => 'coolify-'.$this->workload->uuid.'-main',
        'image' => $this->revision->image,
    ])]);

    DispatchWorkloadDeployment::run($this->operation);

    Http::assertSent(fn ($request): bool => $request['network_name'] === 'coolify-'.$this->node->uuid
        && $request['network_subnet'] === '198.18.0.0/24'
        && $request['container_ip'] === '198.18.0.2'
        && $request['dns_server'] === $this->node->fresh()->wireguard_ip);
});

it('assigns an internal dns name to a clustered workload without baking it into the labels', function () {
    $cluster = CreateNodeCluster::run($this->node->team, User::factory()->create(), 'Mesh');
    AssignNodeToCluster::run($cluster, $this->node);
    expect($this->workload->fresh()->internal_dns_name)->toBeNull();
    $revisionBefore = $cluster->refresh()->desired_revision;
    Http::fake(['*/v1/commands/workload.deploy' => Http::response([
        'command_id' => $this->operation->uuid,
        'observed_at_unix_ms' => 1_700_000_000_000,
        'runtime_id' => 'runtime-123',
        'name' => 'coolify-'.$this->workload->uuid.'-main',
        'image' => $this->revision->image,
    ])]);

    DispatchWorkloadDeployment::run($this->operation);

    expect($this->workload->fresh()->internal_dns_name)->toBe('example-app');
    Http::assertSent(fn ($request): bool => str_ends_with($request->url(), '/v1/commands/workload.deploy')
        && ! array_key_exists('coolify.dns_name', $request['labels'])
        && $request['labels']['coolify.workload'] === $this->workload->uuid);
    expect($cluster->refresh()->desired_revision)->toBe($revisionBefore + 1);
});

it('does not add a dns name label for a workload outside a cluster', function () {
    Http::fake(['*/v1/commands/workload.deploy' => Http::response([
        'command_id' => $this->operation->uuid,
        'observed_at_unix_ms' => 1_700_000_000_000,
        'runtime_id' => 'runtime-123',
        'name' => 'coolify-'.$this->workload->uuid.'-main',
        'image' => $this->revision->image,
    ])]);

    DispatchWorkloadDeployment::run($this->operation);

    Http::assertSent(fn ($request): bool => str_ends_with($request->url(), '/v1/commands/workload.deploy')
        && ! array_key_exists('coolify.dns_name', $request['labels']));
});

it('fails when the deployed revision is not running after inventory refresh', function () {
    Http::fake(function ($request) {
        if (str_ends_with($request->url(), '/v1/commands/workload.deploy')) {
            return Http::response([
                'command_id' => $this->operation->uuid,
                'observed_at_unix_ms' => 1_700_000_000_000,
                'runtime_id' => 'runtime-123',
                'name' => 'coolify-'.$this->workload->uuid.'-main',
                'image' => $this->revision->image,
            ]);
        }

        return Http::response([
            'command_id' => 'inventory-1',
            'observed_at_unix_ms' => 1_700_000_000_100,
            'containers' => [],
        ]);
    });

    (new DeployNodeWorkloadJob($this->operation->id))->handle();

    expect($this->operation->refresh()->status)->toBe(NodeOperationStatus::FAILED)
        ->and($this->operation->result['verification']['converged'])->toBeFalse()
        ->and($this->operation->error)->toBe('The requested workload revision is not running.');
});

it('replays an uncertain deployment with the same operation UUID instead of trusting the running container', function () {
    $this->operation->update([
        'status' => NodeOperationStatus::UNCERTAIN,
        'error' => 'The deployment result is unknown.',
        'dispatched_at' => Carbon::createFromTimestampMs(1_700_000_000_000),
    ]);
    Http::fake(function ($request) {
        if (str_ends_with($request->url(), '/v1/commands/workload.deploy')) {
            // The Sentinel command journal returns the stored result of the first attempt.
            return Http::response([
                'command_id' => $request['command_id'],
                'observed_at_unix_ms' => 1_700_000_000_090,
                'runtime_id' => 'runtime-existing',
                'name' => $request['name'],
                'image' => $request['image'],
            ]);
        }

        return Http::response([
            'command_id' => 'inventory-1',
            'observed_at_unix_ms' => 1_700_000_000_100,
            'containers' => [[
                'runtime_id' => 'runtime-existing',
                'name' => 'coolify-'.$this->workload->uuid.'-main',
                'image' => $this->revision->image,
                'state' => 'running',
                'health_status' => null,
                'restart_count' => 0,
                'ports' => [],
                'started_at_unix_ms' => 1_700_000_000_050,
                'labels' => [
                    'coolify.managed' => 'true',
                    'coolify.instance' => '0c5d1f3e-6a27-4b89-9c1d-2e4f6a8b0c1d',
                    'coolify.workload' => $this->workload->uuid,
                    'coolify.revision' => $this->revision->uuid,
                    'coolify.component' => 'main',
                ],
            ]],
        ]);
    });

    (new DeployNodeWorkloadJob($this->operation->id))->handle();

    expect($this->operation->refresh()->status)->toBe(NodeOperationStatus::SUCCEEDED)
        ->and($this->operation->attempt_count)->toBe(1)
        ->and($this->operation->result['command_id'])->toBe($this->operation->uuid)
        ->and($this->operation->result['verification']['runtime_id'])->toBe('runtime-existing');
    Http::assertSent(fn ($request) => str_ends_with($request->url(), '/v1/commands/workload.deploy')
        && $request['command_id'] === $this->operation->uuid);
});

it('keeps recovery uncertain when Flux remains unavailable', function () {
    $this->operation->update([
        'status' => NodeOperationStatus::UNCERTAIN,
        'error' => 'The deployment result is unknown.',
    ]);
    Http::fake(fn () => throw new ConnectionException('connection lost'));

    (new DeployNodeWorkloadJob($this->operation->id))->handle();

    expect($this->operation->refresh()->status)->toBe(NodeOperationStatus::UNCERTAIN)
        ->and($this->operation->error)->toBe('The deployment result is unknown.');
});

it('marks an explicit Sentinel failure as failed with the reported reason', function () {
    Http::fake(['*/v1/commands/workload.deploy' => Http::response('listen tcp4 10.240.0.2:8080: bind: address already in use', 502)]);

    (new DeployNodeWorkloadJob($this->operation->id))->handle();

    expect($this->operation->refresh()->status)->toBe(NodeOperationStatus::FAILED)
        ->and($this->operation->error)->toBe('Flux rejected the deployment with HTTP 502: listen tcp4 10.240.0.2:8080: bind: address already in use');
});

it('marks an unknown transport outcome as uncertain', function () {
    Http::fake(fn () => throw new ConnectionException('connection lost'));

    (new DeployNodeWorkloadJob($this->operation->id))->handle();

    expect($this->operation->refresh()->status)->toBe(NodeOperationStatus::UNCERTAIN)
        ->and($this->operation->error)->toBe('The deployment result is unknown.');
});

it('leaves an operation alone when another worker already started it', function () {
    $this->operation->update(['status' => NodeOperationStatus::RUNNING, 'started_at' => now()]);
    Http::preventStrayRequests();

    (new DeployNodeWorkloadJob($this->operation->id))->handle();

    expect($this->operation->refresh()->status)->toBe(NodeOperationStatus::RUNNING)
        ->and($this->operation->error)->toBeNull();
    Http::assertNothingSent();
});

it('does not dispatch a completed operation again', function () {
    $this->operation->update(['status' => NodeOperationStatus::SUCCEEDED, 'completed_at' => now()]);
    Http::preventStrayRequests();

    (new DeployNodeWorkloadJob($this->operation->id))->handle();

    Http::assertNothingSent();
});

it('queues an assigned revision from the Node page without storing environment values', function () {
    config()->set('app.env', 'local');
    setNodesEnabled(true);
    $user = User::factory()->create();
    $team = $user->teams()->firstOrFail();
    $cluster = NodeCluster::factory()->create(['team_id' => $team->id]);
    $node = Node::factory()->create(deploymentReadyNodeAttributes($team->id, $this->key->id, $cluster->id));
    // Without the Coolify default variables, the current environment matches the revision, so it is deployed as is.
    $workload = NodeWorkload::factory()->create(['team_id' => $team->id, 'include_coolify_default_variables' => false]);
    $node->workloads()->attach($workload);
    $revision = NodeWorkloadRevision::factory()->create([
        'node_workload_id' => $workload->id,
        'environment' => ['SECRET' => 'do-not-store'],
    ]);
    $workload->environment_variables()->create(['key' => 'SECRET', 'value' => 'do-not-store']);
    $this->actingAs($user);
    session(['currentTeam' => $team]);
    Queue::fake();

    Livewire::test(Show::class, ['node_uuid' => $node->uuid, 'section' => 'workloads'])
        ->assertSee('Workloads')
        ->assertSee('Unknown')
        ->assertSee('Deploy')
        ->assertDontSee('Recent activity')
        ->call('deployRevision', $revision->uuid)
        ->assertDispatched('success');

    $operation = $node->operations()->firstOrFail();
    expect($operation->request)->toBe([
        'revision_uuid' => $revision->uuid,
        'configuration_hash' => $revision->configuration_hash,
        'pull_policy' => 'newer',
        'instance' => 1,
    ]);
    Queue::assertPushed(
        DeployNodeWorkloadJob::class,
        fn ($job) => $job->operationId === $operation->id,
    );
});

it('deploys the current environment variables from the node page', function () {
    config()->set('app.env', 'local');
    setNodesEnabled(true);
    $user = User::factory()->create();
    $team = $user->teams()->firstOrFail();
    $cluster = NodeCluster::factory()->create(['team_id' => $team->id]);
    $node = Node::factory()->create(deploymentReadyNodeAttributes($team->id, $this->key->id, $cluster->id));
    $workload = NodeWorkload::factory()->create(['team_id' => $team->id]);
    $node->workloads()->attach($workload);
    $revision = NodeWorkloadRevision::factory()->create(['node_workload_id' => $workload->id, 'environment' => []]);
    $workload->environment_variables()->create(['key' => 'APP_ENV', 'value' => 'production']);
    $this->actingAs($user);
    session(['currentTeam' => $team]);
    Queue::fake();

    Livewire::test(Show::class, ['node_uuid' => $node->uuid, 'section' => 'workloads'])
        ->call('deployRevision', $revision->uuid)
        ->assertDispatched('success');

    $deployed = $node->operations()->firstOrFail()->revision;
    // The Coolify default variables are on by default; this workload has no project or environment.
    expect($deployed->id)->not->toBe($revision->id)
        ->and($deployed->environment)->toBe(['APP_ENV' => 'production', 'COOLIFY_APP_NAME' => $workload->name]);
});

it('queues an uncertain deployment again with the same operation identity', function () {
    config()->set('app.env', 'local');
    setNodesEnabled(true);
    $user = User::factory()->create();
    $team = $user->teams()->firstOrFail();
    $node = Node::factory()->create(['team_id' => $team->id, 'private_key_id' => $this->key->id]);
    $operation = NodeOperation::factory()->create([
        'node_id' => $node->id,
        'status' => NodeOperationStatus::UNCERTAIN,
        'command_type' => 'workload.deploy.v1',
    ]);
    $this->actingAs($user);
    session(['currentTeam' => $team]);
    Queue::fake();

    Livewire::test(Activity::class, ['node_uuid' => $node->uuid])
        ->call('retryOperation', $operation->uuid)
        ->assertDispatched('success');

    Queue::assertPushed(
        DeployNodeWorkloadJob::class,
        fn ($job) => $job->operationId === $operation->id,
    );
});

it('cannot deploy a revision that is not assigned to the Node', function () {
    config()->set('app.env', 'local');
    setNodesEnabled(true);
    $user = User::factory()->create();
    $team = $user->teams()->firstOrFail();
    $node = Node::factory()->create(['team_id' => $team->id, 'private_key_id' => $this->key->id]);
    $workload = NodeWorkload::factory()->create(['team_id' => $team->id]);
    $revision = NodeWorkloadRevision::factory()->create(['node_workload_id' => $workload->id]);
    $this->actingAs($user);
    session(['currentTeam' => $team]);
    Queue::fake();

    Livewire::test(Show::class, ['node_uuid' => $node->uuid])
        ->call('deployRevision', $revision->uuid);

    expect($node->operations()->count())->toBe(0);
    Queue::assertNothingPushed();
});

it('records a queue failure before dispatch', function () {
    (new DeployNodeWorkloadJob($this->operation->id))->failed(new RuntimeException('worker stopped'));

    expect($this->operation->refresh()->status)->toBe(NodeOperationStatus::FAILED)
        ->and($this->operation->error)->toBe('The deployment worker stopped before dispatch.');
});

it('allows the same revision to be deployed again after a final operation', function () {
    config()->set('app.env', 'local');
    setNodesEnabled(true);
    $user = User::factory()->create();
    $team = $user->teams()->firstOrFail();
    $cluster = NodeCluster::factory()->create(['team_id' => $team->id]);
    $node = Node::factory()->create(deploymentReadyNodeAttributes($team->id, $this->key->id, $cluster->id));
    $workload = NodeWorkload::factory()->create(['team_id' => $team->id]);
    $node->workloads()->attach($workload);
    $revision = NodeWorkloadRevision::factory()->create(['node_workload_id' => $workload->id]);
    $this->actingAs($user);
    session(['currentTeam' => $team]);
    Queue::fake();

    Livewire::test(Show::class, ['node_uuid' => $node->uuid])->call('deployRevision', $revision->uuid);
    $node->operations()->firstOrFail()->update([
        'status' => NodeOperationStatus::SUCCEEDED,
        'completed_at' => now(),
    ]);
    Livewire::test(Show::class, ['node_uuid' => $node->uuid])
        ->call('deployRevision', $revision->uuid)
        ->assertDispatched('success');

    expect($node->operations()->count())->toBe(2)
        ->and($node->operations()->pluck('idempotency_key')->unique()->count())->toBe(2);
    Queue::assertPushed(DeployNodeWorkloadJob::class, 2);
});

it('does not queue a second deployment while the same revision is active', function () {
    config()->set('app.env', 'local');
    setNodesEnabled(true);
    $user = User::factory()->create();
    $team = $user->teams()->firstOrFail();
    $cluster = NodeCluster::factory()->create(['team_id' => $team->id]);
    $node = Node::factory()->create(deploymentReadyNodeAttributes($team->id, $this->key->id, $cluster->id));
    $workload = NodeWorkload::factory()->create(['team_id' => $team->id]);
    $node->workloads()->attach($workload);
    $revision = NodeWorkloadRevision::factory()->create(['node_workload_id' => $workload->id]);
    $this->actingAs($user);
    session(['currentTeam' => $team]);
    Queue::fake();
    $component = Livewire::test(Show::class, ['node_uuid' => $node->uuid]);

    $component->call('deployRevision', $revision->uuid);
    $node->operations()->firstOrFail()->update(['status' => NodeOperationStatus::VERIFYING]);
    $component->call('deployRevision', $revision->uuid)->assertDispatched('info');

    expect($node->operations()->count())->toBe(1);
    Queue::assertPushed(DeployNodeWorkloadJob::class, 1);
});

function deploymentReadyNodeAttributes(int $teamId, int $privateKeyId, int $clusterId): array
{
    return [
        'team_id' => $teamId,
        'private_key_id' => $privateKeyId,
        'node_cluster_id' => $clusterId,
        'is_usable' => true,
        'is_reachable' => true,
        'metadata' => [
            'cpu_usage_percent' => 10,
            'memory_bytes' => 1_000,
            'memory_used_bytes' => 100,
            'disk_total_bytes' => 1_000,
            'disk_available_bytes' => 900,
            'collected_at' => now()->toIso8601String(),
        ],
    ];
}
