<?php

use App\Enums\NodeWorkloadSourceType;
use App\Http\Controllers\Webhook\Concerns\MatchesManualWebhookApplications;
use App\Http\Controllers\Webhook\Concerns\StartsClusterWebhookBuilds;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

/**
 * Turning Nodes off in Settings > Advanced hides the cluster pages and blocks new cluster work,
 * also through the API, the cluster upload, `/deploy`, and the Git webhooks.
 */
beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], ['is_api_enabled' => true]));
    setNodesEnabled(false);
    Queue::fake();

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner->id, ['role' => 'owner']);
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $this->cluster = NodeCluster::factory()->create(['team_id' => $this->team->id, 'network_status' => 'active']);
    $this->workload = NodeWorkload::factory()->create([
        'team_id' => $this->team->id,
        'project_id' => $project->id,
        'environment_id' => $environment->id,
        'source_type' => NodeWorkloadSourceType::DOCKERFILE,
        'git_repository' => 'https://github.com/example/repo',
        'git_branch' => 'main',
    ]);
    $this->headers = ['Authorization' => 'Bearer '.$this->owner->createToken('nodes-off', ['root'], teamId: $this->team->id)->plainTextToken];
});

it('hides the cluster API with Nodes off', function (string $method, string $path) {
    $path = str_replace(['{cluster}', '{workload}'], [$this->cluster->uuid, $this->workload->uuid], $path);

    $this->withHeaders($this->headers)->json($method, $path)->assertNotFound();
})->with([
    ['GET', '/api/v1/clusters'],
    ['GET', '/api/v1/clusters/{cluster}'],
    ['POST', '/api/v1/clusters'],
    ['GET', '/api/v1/nodes'],
    ['GET', '/api/v1/cluster-applications'],
    ['GET', '/api/v1/cluster-applications/{workload}'],
    ['POST', '/api/v1/cluster-applications/{workload}/deploy'],
    ['GET', '/api/v1/cluster-databases'],
    ['GET', '/api/v1/cluster-stacks'],
    ['GET', '/api/v1/cluster-applications/{workload}/scheduled-tasks'],
]);

it('keeps the cluster API with Nodes on', function () {
    setNodesEnabled(true);

    $this->withHeaders($this->headers)->getJson('/api/v1/clusters')->assertOk();
});

it('hides the cluster database upload with Nodes off', function () {
    $this->team->update(['show_boarding' => false]);
    $this->workload->update(['database_type' => 'postgresql']);

    $this->actingAs($this->owner)
        ->withSession(['currentTeam' => $this->team])
        ->post(route('upload.cluster-database', ['workloadUuid' => $this->workload->uuid]))
        ->assertNotFound()
        ->assertDontSee('Database not found.');
});

it('does not deploy a cluster application through /deploy with Nodes off', function () {
    // Like an unknown UUID on v4.
    $this->withHeaders($this->headers)->postJson('/api/v1/deploy?uuid='.$this->workload->uuid)
        ->assertNotFound()
        ->assertJson(['message' => 'No resources found.']);
});

it('starts no cluster webhook builds with Nodes off', function () {
    $webhook = new class
    {
        use MatchesManualWebhookApplications, StartsClusterWebhookBuilds;

        public function workloads(): mixed
        {
            return $this->clusterWebhookWorkloads('example/repo', 'main', null);
        }
    };

    expect($webhook->workloads())->toBeEmpty();

    setNodesEnabled(true);
    expect($webhook->workloads()->pluck('id')->all())->toBe([$this->workload->id]);
});
