<?php

namespace App\Http\Controllers\Web;

use App\Actions\Node\CreateNodeCluster;
use App\Actions\Node\LoadClusterGroups;
use App\Actions\Server\BuildServerListRows;
use App\Actions\Server\LoadDashboardMetrics;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Security\Concerns\AnswersWithSecurityPage;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\Server;
use App\Support\RemembersCanvasView;
use DomainException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Http\Response as HttpResponse;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the server list (Livewire\Server\Index) with its cluster groups
 * (Livewire\NodeCluster\Index), and of the small CPU and memory chart
 * of its cards (Livewire\Dashboard\ServerMetricsChart).
 */
class ServerController extends Controller
{
    use AnswersWithSecurityPage, RemembersCanvasView;

    /**
     * @param  array<string, string>  $errors  the field errors of the "New cluster" form
     */
    public function index(array $errors = []): Response|RedirectResponse
    {
        if ($this->prefersCanvasView('servers')) {
            return redirect()->route('server.canvas.index');
        }

        $servers = Server::ownedByCurrentTeamCached();
        $rows = BuildServerListRows::run($servers, absoluteUrls: false);
        $metricsEnabled = $servers->mapWithKeys(fn (Server $server): array => [$server->uuid => $server->isMetricsEnabled()]);

        $nodesEnabled = nodesEnabled();
        if (nodesInUse()) {
            $this->authorize('viewAny', NodeCluster::class);
        }

        return Inertia::render('Server/Index', [
            'title' => ($nodesEnabled ? 'Servers & Clusters' : 'Servers').' | Coolify',
            'clusterServersEnabled' => $nodesEnabled,
            // Livewire\NodeCluster\Index: existing clusters stay listed while Nodes are off, so that owners can stop and
            // delete them. A closure, because the page reloads only this prop while a cluster network syncs.
            'clusterGroups' => nodesInUse() ? fn (): array => $this->clusterGroups() : null,
            'servers' => $rows->map(fn (array $row): array => [
                ...$row,
                'addressUrl' => route('server.address', ['uuid' => $row['uuid']], absolute: false),
                'metricsUrl' => $metricsEnabled[$row['uuid']] ? route('server.dashboard-metrics', ['uuid' => $row['uuid']], absolute: false) : null,
            ])->values(),
            'showPatches' => $rows->pluck('patchStatus')->filter()->isNotEmpty(),
            'viewMode' => $this->listView('servers', 'table'),
            'canCreate' => Gate::allows('createAnyResource'),
            'canCreateClusterServer' => $nodesEnabled && Gate::allows('create', Node::class),
            'canCreateCluster' => Gate::allows('create', NodeCluster::class),
            'urls' => [
                'create' => route('server.create', absolute: false),
                'createClusterServer' => route('node.onboarding', absolute: false),
                'storeCluster' => route('server.clusters.store', absolute: false),
                'list' => route('server.index', absolute: false),
                'canvas' => route('server.canvas.index', absolute: false),
                'saveView' => route('shell.list-view', ['page' => 'servers'], absolute: false),
            ],
            ...($errors === [] ? [] : ['errors' => $errors]),
        ]);
    }

    /**
     * Livewire\NodeCluster\Index::createCluster(): field errors show below their fields; a created cluster closes the
     * dialog (`clusterCreated` flash).
     */
    public function storeCluster(Request $request): Response|RedirectResponse
    {
        $this->authorize('create', NodeCluster::class);
        $this->keepPageUrl($request, 'server.index');
        $team = currentTeam();

        $validation = Validator::make($request->only(['name', 'description', 'cidr']), CreateNodeCluster::rules($team));
        if ($validation->fails()) {
            return $this->index($this->firstErrors($validation->errors()->messages()));
        }
        $validated = $validation->validated();

        try {
            CreateNodeCluster::run(
                $team,
                $request->user(),
                $validated['name'],
                blank($validated['description'] ?? null) ? null : $validated['description'],
                blank($validated['cidr'] ?? null) ? null : $validated['cidr'],
            );
        } catch (DomainException $exception) {
            return $this->index(['cidr' => $exception->getMessage()]);
        }

        Inertia::flash('clusterCreated', true);
        $this->flashToast('success', 'Cluster created.');

        return $this->index();
    }

    /**
     * The view data of livewire/node-cluster/index.blade.php and its partials/server-table.blade.php.
     *
     * @return array{reconciling: bool, clusters: list<array<string, mixed>>, unassigned: list<array<string, mixed>>}
     */
    private function clusterGroups(): array
    {
        ['clusters' => $clusters, 'unassignedNodes' => $unassignedNodes, 'sentinelRelease' => $sentinelRelease] = LoadClusterGroups::run(currentTeam()->id);

        return [
            'reconciling' => $clusters->contains('network_status', 'reconciling'),
            'clusters' => $clusters->map(fn (NodeCluster $cluster): array => [
                'uuid' => $cluster->uuid,
                'name' => $cluster->name,
                'description' => $cluster->description,
                'href' => route('node-cluster.show', ['cluster_uuid' => $cluster->uuid], absolute: false),
                'networkBadge' => $cluster->showsNetworkStatusBadge()
                    ? ['status' => $cluster->networkStatusLabel(), 'type' => $cluster->networkStatusBadgeType()]
                    : null,
                'nodes' => $cluster->nodes->map(fn (Node $node): array => $this->nodeRow($node, $cluster, $sentinelRelease))->values()->all(),
            ])->values()->all(),
            'unassigned' => $unassignedNodes->map(fn (Node $node): array => $this->nodeRow($node, null, $sentinelRelease))->values()->all(),
        ];
    }

    /**
     * @param  array{version: string, digest: string, image: string}|null  $sentinelRelease
     * @return array<string, mixed>
     */
    private function nodeRow(Node $node, ?NodeCluster $cluster, ?array $sentinelRelease): array
    {
        return [
            'uuid' => $node->uuid,
            'name' => $node->name,
            'description' => $node->description,
            'href' => route('node.show', ['node_uuid' => $node->uuid], absolute: false),
            'architecture' => $node->cpuArchitecture(),
            'ingress' => NodeCluster::ingressBadge($cluster ? $cluster->nodeIngressState($node) : ($node->is_ingress ? 'on' : 'off')),
            'sentinelVersion' => $node->runningSentinelVersion(),
            'needsSentinelUpgrade' => $node->needsSentinelUpgrade($sentinelRelease),
            'status' => $node->statusBadge(),
        ];
    }

    /**
     * Livewire: Server\Index::loadServerAddress(). The list loads one address on reveal or copy, so the page
     * never puts the addresses in its props.
     */
    public function address(string $uuid): JsonResponse
    {
        $server = Server::whereTeamId(currentTeam()->id)->where('uuid', $uuid)->firstOrFail(['id', 'team_id', 'ip']);
        $this->authorize('view', $server);

        return response()->json(['address' => $server->ip]);
    }

    /**
     * Livewire: ServerMetricsChart::loadData(). 204 when there is nothing new, so the chart keeps its data.
     */
    public function dashboardMetrics(string $uuid): JsonResponse|HttpResponse
    {
        $server = Server::ownedByCurrentTeam()->where('uuid', $uuid)->firstOrFail();
        $this->authorize('view', $server);

        $metrics = LoadDashboardMetrics::run($server);

        return $metrics === null ? response()->noContent() : response()->json($metrics);
    }
}
