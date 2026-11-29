<?php

use App\Jobs\InspectNodeClusterNetworksJob;
use App\Jobs\NotifyNodeHealthJob;
use App\Jobs\RecoverStaleNodeOperationsJob;
use App\Jobs\RefreshConnectedNodesJob;
use App\Jobs\RefreshNodeContainersJob;
use App\Jobs\RefreshNodeInformationJob;
use App\Jobs\RenewNodeDatabaseSslCertificatesJob;
use App\Models\InstanceSettings;
use App\Models\Node;
use App\Models\PrivateKey;
use App\Models\Team;
use Illuminate\Console\Scheduling\Schedule;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    $team = Team::factory()->create();
    $key = PrivateKey::factory()->create(['team_id' => $team->id]);
    $this->node = Node::factory()->create([
        'team_id' => $team->id,
        'private_key_id' => $key->id,
        'is_usable' => true,
    ]);
});

it('queues inventory only for usable Nodes with a recent Flux heartbeat without the development gate', function () {
    setNodesEnabled(false);
    $this->node->update(['is_reachable' => false]);
    $stale = Node::factory()->create(['is_usable' => true, 'is_reachable' => true, 'private_key_id' => $this->node->private_key_id]);
    $unusable = Node::factory()->create(['is_usable' => false, 'is_reachable' => true, 'private_key_id' => $this->node->private_key_id]);
    Cache::put($this->node->cacheKey(), ['status' => 'connected', 'last_heartbeat_at' => now()->subSeconds(30)->toIso8601String()]);
    Cache::put($stale->cacheKey(), ['status' => 'connected', 'last_heartbeat_at' => now()->subMinutes(3)->toIso8601String()]);
    Cache::put($unusable->cacheKey(), ['status' => 'connected', 'last_heartbeat_at' => now()->toIso8601String()]);
    Queue::fake();

    (new RefreshConnectedNodesJob)->handle();

    Queue::assertPushed(RefreshNodeContainersJob::class, 1);
    Queue::assertPushed(RefreshNodeInformationJob::class, 1);
    Queue::assertPushed(RefreshNodeInformationJob::class, fn ($job) => $job->nodeId === $this->node->id && $job->delay !== null);
    Queue::assertPushed(RefreshNodeContainersJob::class, fn ($job) => $job->nodeId === $this->node->id && $job->delay !== null);

    expect($this->node->refresh()->is_reachable)->toBeTrue()
        ->and($stale->refresh()->is_reachable)->toBeFalse()
        ->and(Cache::get($stale->cacheKey()))->toMatchArray(['status' => 'unavailable'])
        ->and($unusable->refresh()->is_reachable)->toBeTrue();
});

it('refreshes resource information for one Node', function () {
    config()->set('constants.flux.internal_url', 'http://flux:7080');
    config()->set('constants.flux.internal_token', 'secret');
    Http::fake(['*/v1/commands/system.info' => Http::response([
        'command_id' => 'information-1',
        'observed_at_unix_ms' => 1_700_000_000_000,
        'sentinel_version' => 'main',
        'cpu_usage_percent' => 12.5,
    ])]);
    Cache::put($this->node->cacheKey(), ['status' => 'connected', 'last_heartbeat_at' => now()->toIso8601String()]);

    (new RefreshNodeInformationJob($this->node->id))->handle();

    expect($this->node->fresh()->metadata)->toMatchArray(['cpu_usage_percent' => 12.5]);
});

it('refreshes the complete container inventory for one Node', function () {
    config()->set('constants.flux.internal_url', 'http://flux:7080');
    config()->set('constants.flux.internal_token', 'secret');
    Http::fake(['*/v1/commands/container.list' => Http::response([
        'command_id' => 'inventory-1',
        'observed_at_unix_ms' => 1_700_000_000_000,
        'containers' => [],
    ])]);
    Cache::put($this->node->cacheKey(), ['status' => 'connected', 'last_heartbeat_at' => now()->toIso8601String()]);

    (new RefreshNodeContainersJob($this->node->id))->handle();

    Http::assertSentCount(1);
});

it('schedules connected Node inventory every minute on one scheduler', function () {
    $event = collect(app(Schedule::class)->events())->first(
        fn ($event) => str_contains((string) $event->description, RefreshConnectedNodesJob::class),
    );

    expect($event)->not->toBeNull()
        ->and($event->expression)->toBe('* * * * *')
        ->and($event->onOneServer)->toBeTrue();
});

it('runs the Node jobs only while Nodes are in use', function (string $job) {
    $event = collect(app(Schedule::class)->events())->first(
        fn ($event) => str_contains((string) $event->description, $job),
    );
    expect($event)->not->toBeNull();

    setNodesEnabled(false);
    expect($event->filtersPass(app()))->toBeTrue();

    // An instance without Nodes (most v4 instances) queues none of them.
    Node::query()->delete();
    expect($event->filtersPass(app()))->toBeFalse();

    setNodesEnabled(true);
    expect($event->filtersPass(app()))->toBeTrue();
})->with([
    RefreshConnectedNodesJob::class,
    NotifyNodeHealthJob::class,
    RecoverStaleNodeOperationsJob::class,
    InspectNodeClusterNetworksJob::class,
    RenewNodeDatabaseSslCertificatesJob::class,
]);
