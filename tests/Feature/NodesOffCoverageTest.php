<?php

use App\Enums\NodeWorkloadSourceType;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Console\Scheduling\Event;
use Illuminate\Console\Scheduling\Schedule;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Routing\RedirectController;
use Illuminate\Routing\Route as RoutingRoute;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Route;
use Livewire\Component;

uses(RefreshDatabase::class);

/**
 * With Nodes off in Settings > Advanced and no Node, v4 must work as on `next`: no cluster route, page, or scheduled
 * Node job. These tests find every Node route and job by name, so a new one without the gate fails here.
 */
const NODE_NAME_PATTERN = '/cluster|node|(?<!in)flux|registry-cred/i';

/**
 * Routes that stay open while Nodes are off, with the reason.
 *
 * @var array<string, string>
 */
const NODES_OFF_OPEN_ROUTES = [
    'settings/advanced/nodes' => 'The switch that turns Nodes on',
    'settings/advanced/flux-url' => 'Belongs to the same card as the switch, and only stores a URL',
    'api/v1/internal/sentinel/control/events' => 'Flux events keep existing Nodes connected; the controller checks nodesInUse()',
];

/**
 * Scheduled Node jobs that also run while Nodes are off, with the reason.
 *
 * @var array<string, string>
 */
const NODES_OFF_SCHEDULED_JOBS = [
    'cleanup:node-operations' => 'Only deletes old node_operations rows, also after the last Node is deleted',
];

/** @return Collection<int, RoutingRoute> */
function nodeRoutes(): Collection
{
    return collect(Route::getRoutes()->getRoutes())
        ->filter(fn (RoutingRoute $route): bool => preg_match(NODE_NAME_PATTERN, $route->uri().' '.$route->getActionName()) === 1)
        // Redirects of old URLs lead to the gated pages.
        ->reject(fn (RoutingRoute $route): bool => ltrim($route->getActionName(), '\\') === RedirectController::class)
        ->values();
}

/** A page has a Livewire and a Svelte version (Route::ui()), or it is a Livewire component. */
function isClusterPage(RoutingRoute $route): bool
{
    return isset($route->action['ui']) || is_subclass_of($route->getActionName(), Component::class);
}

/** @return Collection<int, Event> */
function nodeScheduleEvents(): Collection
{
    return collect(app(Schedule::class)->events())
        ->filter(fn (Event $event): bool => preg_match(NODE_NAME_PATTERN, (string) ($event->description ?: $event->command)) === 1)
        ->values();
}

it('gates every cluster API and controller route with the nodes.enabled middleware', function () {
    $routes = nodeRoutes()
        ->reject(fn (RoutingRoute $route): bool => isClusterPage($route))
        ->reject(fn (RoutingRoute $route): bool => array_key_exists($route->uri(), NODES_OFF_OPEN_ROUTES));

    expect($routes->count())->toBeGreaterThan(50);

    $ungated = $routes
        ->reject(fn (RoutingRoute $route): bool => array_intersect(['nodes.enabled', 'nodes.enabled:create'], $route->gatherMiddleware()) !== [])
        ->map(fn (RoutingRoute $route): string => implode('|', $route->methods()).' '.$route->uri())
        ->values()
        ->all();

    expect($ungated)->toBe([]);
});

describe('cluster pages', function () {
    beforeEach(function () {
        InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], []));
        Queue::fake();
        Http::fake();
        Process::fake();

        // The root team, so that instance-wide pages such as Settings > Cluster trust are allowed.
        $this->team = Team::factory()->create(['id' => 0, 'show_boarding' => false]);
        $this->owner = User::factory()->create();
        $this->team->members()->attach($this->owner->id, ['role' => 'owner']);
        $project = Project::factory()->create(['team_id' => $this->team->id]);
        $environment = Environment::factory()->create(['project_id' => $project->id]);
        $cluster = NodeCluster::factory()->create(['team_id' => $this->team->id, 'network_status' => 'active']);
        $node = Node::factory()->create(['team_id' => $this->team->id, 'node_cluster_id' => $cluster->id]);
        // A Git application has the Previews and Advanced pages, a database has the Import page.
        $workload = NodeWorkload::factory()->create([
            'team_id' => $this->team->id,
            'project_id' => $project->id,
            'environment_id' => $environment->id,
            'source_type' => NodeWorkloadSourceType::DOCKERFILE,
            'git_repository' => 'https://github.com/example/repo',
            'git_branch' => 'main',
        ]);
        $this->databaseWorkload = NodeWorkload::factory()->create([
            'team_id' => $this->team->id,
            'project_id' => $project->id,
            'environment_id' => $environment->id,
            'database_type' => 'postgresql',
        ]);
        $stack = NodeStack::factory()->create(['node_cluster_id' => $cluster->id, 'project_id' => $project->id, 'environment_id' => $environment->id]);

        $this->parameters = [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $environment->uuid,
            'cluster_uuid' => $cluster->uuid,
            'node_uuid' => $node->uuid,
            'workload_uuid' => $workload->uuid,
            'stack_uuid' => $stack->uuid,
        ];
        Cache::flush();
    });

    /** GET each cluster page; returns the status by page, for pages whose parameters all resolve. */
    function clusterPageStatuses(object $test): array
    {
        $statuses = [];
        foreach (nodeRoutes()->filter(fn (RoutingRoute $route): bool => isClusterPage($route)) as $route) {
            if (array_diff($route->parameterNames(), array_keys($test->parameters)) !== []) {
                continue;
            }
            $parameters = str_ends_with($route->uri(), '/import')
                ? ['workload_uuid' => $test->databaseWorkload->uuid] + $test->parameters
                : $test->parameters;
            $url = '/'.ltrim(str_replace(
                array_map(fn (string $name): string => '{'.$name.'}', array_keys($parameters)),
                array_values($parameters),
                $route->uri(),
            ), '/');
            $statuses[$route->uri()] = $test->actingAs($test->owner)
                ->withSession(['currentTeam' => $test->team])
                ->get($url)
                ->getStatusCode();
        }

        return $statuses;
    }

    it('returns 404 for every cluster page with Nodes off and no Node', function () {
        setNodesEnabled(false);
        // While a Node exists, its pages stay open, so that the owner can stop and delete it.
        Node::query()->delete();

        $statuses = clusterPageStatuses($this);

        expect(count($statuses))->toBeGreaterThan(30)
            ->and(array_filter($statuses, fn (int $status): bool => $status !== 404))->toBe([]);
    });

    it('finds the records of every cluster page with Nodes on', function () {
        setNodesEnabled(true);

        // Proves that the 404s with Nodes off come from the gate, not from records that the page cannot find.
        expect(array_filter(clusterPageStatuses($this), fn (int $status): bool => $status === 404))->toBe([]);
    });
});

describe('Node scheduler jobs', function () {
    beforeEach(function () {
        InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], []));
    });

    it('runs no Node job with Nodes off and no Node', function () {
        setNodesEnabled(false);

        $events = nodeScheduleEvents();

        expect($events->count())->toBeGreaterThanOrEqual(10)
            ->and($events->filter(fn (Event $event): bool => $event->filtersPass(app()))
                ->reject(fn (Event $event): bool => array_key_exists((string) $event->description, NODES_OFF_SCHEDULED_JOBS))
                ->map(fn (Event $event): string => (string) ($event->description ?: $event->command))
                ->values()
                ->all())->toBe([]);
    });

    it('runs every Node job with Nodes on', function () {
        setNodesEnabled(true);

        expect(nodeScheduleEvents()->reject(fn (Event $event): bool => $event->filtersPass(app()))->all())->toBe([]);
    });
});
