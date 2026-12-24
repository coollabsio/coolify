<?php

namespace App\Http\Controllers\Web\Cluster;

use App\Actions\Node\FailOverNode;
use App\Actions\Node\NotifyNodeReachability;
use App\Actions\Node\UpgradeSentinel;
use App\Http\Controllers\Controller;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeFirewallRule;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\User;
use App\Support\ClusterLayout;
use App\Support\ClusterPageData;
use Carbon\CarbonInterval;
use Illuminate\Http\Request;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the cluster pages (Livewire\NodeCluster\Show). Each route renders
 * pages/Cluster/{Page}.svelte with these props:
 * - `clusterLayout` (App\Support\ClusterLayout) and `data`: what the page shows. A poll and each action reload them.
 * - `form`: the saved values of the settings forms. Only a page visit and a save load them, so a poll keeps the edits,
 *   like the properties of the Livewire component.
 *
 * The actions are in ClusterActionController.
 */
class ClusterPageController extends Controller
{
    use FindsClusterRecords;

    /** Route name => page component and title. */
    private const PAGES = [
        'node-cluster.show' => ['Cluster/General', 'General'],
        'node-cluster.resources' => ['Cluster/Resources', 'Resources'],
        'node-cluster.nodes' => ['Cluster/Servers', 'Servers'],
        'node-cluster.firewall' => ['Cluster/Firewall', 'Firewall'],
        'node-cluster.advanced' => ['Cluster/Advanced', 'Advanced'],
        'node-cluster.delete' => ['Cluster/Danger', 'Danger Zone'],
    ];

    public function show(Request $request, string $cluster_uuid): Response
    {
        $cluster = $this->findCluster($request, $cluster_uuid);
        $user = $request->user();
        $pageData = new ClusterPageData($cluster, $user);
        [$component, $title] = self::PAGES[$request->route()->getName()];

        return Inertia::render($component, [
            'title' => Str::limit($cluster->name, 24)." > {$title} | Cluster | Coolify",
            ...ClusterLayout::props($cluster, $user),
            'canUpdate' => $user->can('update', $cluster),
            'actionUrl' => route('node-cluster.show', ['cluster_uuid' => $cluster->uuid], absolute: false).'/actions',
            'form' => fn (): array => $pageData->formValues(),
            'data' => fn (): array => match ($component) {
                'Cluster/General' => $this->general($cluster, $pageData),
                'Cluster/Resources' => $pageData->resources($request->string('search')->toString()),
                'Cluster/Servers' => $this->servers($cluster, $pageData, $user),
                'Cluster/Firewall' => $this->firewall($cluster, $pageData),
                'Cluster/Advanced' => $this->advanced($cluster, $pageData, $user),
                'Cluster/Danger' => ['canDelete' => $user->can('delete', $cluster)],
            },
        ]);
    }

    /** @return array<string, mixed> */
    private function general(NodeCluster $cluster, ClusterPageData $pageData): array
    {
        ['nodesCount' => $nodesCount, 'readyNodesCount' => $readyNodesCount] = $pageData->general();

        return [
            'overview' => [
                ['label' => 'Servers ready', 'value' => $readyNodesCount.' / '.$nodesCount],
                ['label' => 'Private network', 'value' => $cluster->cidr],
                ['label' => 'Last synced', 'value' => $cluster->last_reconciled_at?->diffForHumans() ?? 'Never'],
            ],
        ];
    }

    /** @return array<string, mixed> */
    private function servers(NodeCluster $cluster, ClusterPageData $pageData, User $user): array
    {
        $servers = $pageData->servers();
        $clusterRunsBuilds = $cluster->runsBuilds();
        $canUpdate = $user->can('update', $cluster);

        return [
            'canCreateNode' => $user->can('create', Node::class),
            'createNodeUrl' => route('node.onboarding', absolute: false),
            'hasNoOnlineIngressNode' => $cluster->hasNoOnlineIngressNode(),
            'hasPendingNodes' => ClusterPageData::hasPendingNodes($cluster, $servers['nodes'], $clusterRunsBuilds),
            'routedWorkloadsCount' => $servers['routedWorkloadsCount'],
            'ingressNodesCount' => $servers['nodes']->where('is_ingress', true)->count(),
            'nodes' => $servers['nodes']->map(function (Node $node) use ($cluster, $clusterRunsBuilds): array {
                $servesTls = $node->is_ingress && data_get($node->metadata, 'ingress_tls_enabled') === true;

                return [
                    'uuid' => $node->uuid,
                    'name' => $node->name,
                    'description' => $node->description,
                    'href' => route('node.show', ['node_uuid' => $node->uuid], absolute: false),
                    'architecture' => $node->cpuArchitecture(),
                    'isUsable' => (bool) $node->is_usable,
                    'networkState' => $cluster->nodeNetworkState($node),
                    'networkError' => $node->network_error,
                    'isIngress' => (bool) $node->is_ingress,
                    'ingressState' => $cluster->nodeIngressState($node),
                    'servesTls' => $servesTls,
                    'isTlsIssuer' => $cluster->ingress_tls_issuer_node_id === $node->id,
                    'isBuilder' => (bool) $node->is_builder,
                    'buildState' => ClusterPageData::nodeBuildState($node, $clusterRunsBuilds),
                    'buildError' => data_get($node->metadata, 'build_error'),
                ];
            })->values()->all(),
            'availableNodes' => $servers['availableNodes']->map(fn (Node $node): array => ['value' => $node->uuid, 'label' => $node->name])->values()->all(),
            'sentinelUpgrade' => [
                'isRunning' => $servers['sentinelUpgradeRunning'],
                'canStart' => $canUpdate && $servers['sentinelUpgradeNodes']->isNotEmpty() && ! $servers['sentinelUpgradeRunning'],
                'version' => data_get($servers['sentinelRelease'], 'version'),
                'nodesCount' => $servers['sentinelUpgradeNodes']->count(),
                'reconnectTimeout' => CarbonInterval::seconds(UpgradeSentinel::reconnectTimeoutSeconds())->cascade()->forHumans(),
                'log' => $servers['sentinelUpgradeLog']->map(function (NodeOperation $operation): array {
                    [$status, $statusType] = ClusterPageData::upgradeBadge($operation);

                    return [
                        'id' => $operation->uuid,
                        'server' => $operation->node?->name ?? 'Deleted server',
                        'error' => $operation->error,
                        'previousVersion' => data_get($operation->request, 'previous_version') ?? 'unknown',
                        'version' => data_get($operation->request, 'version'),
                        'status' => $status,
                        'statusType' => $statusType,
                        'startedAt' => (string) $operation->created_at,
                        'startedAgo' => $operation->created_at->diffForHumans(),
                        'requestedBy' => $operation->requestedBy?->name ?? 'Automatic',
                    ];
                })->values()->all(),
            ],
        ];
    }

    /** @return array<string, mixed> */
    private function firewall(NodeCluster $cluster, ClusterPageData $pageData): array
    {
        $firewall = $pageData->firewall();

        return [
            'canvas' => [
                'nodes' => $firewall['firewallCanvasNodes'],
                'rules' => $firewall['firewallCanvasRules'],
                'storageKey' => 'coolify-firewall-canvas-'.$cluster->uuid,
            ],
            'systemRules' => collect(ClusterPageData::systemFirewallRules($cluster))
                ->map(fn (string $traffic, string $name): array => ['name' => $name, 'traffic' => $traffic])
                ->values()
                ->all(),
            'sourceOptions' => ClusterPageData::firewallSourceOptions($firewall['nodes'], $firewall['workloads']),
            'destinationOptions' => $firewall['workloads']->map(fn (NodeWorkload $workload): array => ['value' => $workload->uuid, 'label' => $workload->name])->values()->all(),
            'rules' => $firewall['firewallRules']->map(fn (NodeFirewallRule $rule): array => [
                'uuid' => $rule->uuid,
                'source' => $rule->sourceNode?->name ?? $rule->sourceWorkload?->name,
                'destination' => $rule->destinationWorkload->name,
                'protocol' => $rule->protocol,
                'port' => $rule->port,
            ])->values()->all(),
        ];
    }

    /** @return array<string, mixed> */
    private function advanced(NodeCluster $cluster, ClusterPageData $pageData, User $user): array
    {
        $advanced = $pageData->advanced();
        $canUpdate = $user->can('update', $cluster);
        $networkActivated = $cluster->hasActivatedNetwork();
        $secondsForHumans = fn (int $seconds): string => CarbonInterval::seconds($seconds)->cascade()->forHumans();

        return [
            'networkActivated' => $networkActivated,
            'cidrLocked' => $networkActivated || $cluster->nodes()->exists(),
            'failover' => FailOverNode::ENABLED ? [
                'offlineAfter' => $secondsForHumans(NotifyNodeReachability::OFFLINE_AFTER_SECONDS),
                'offlineAfterSeconds' => NotifyNodeReachability::OFFLINE_AFTER_SECONDS,
                'startsAfter' => $secondsForHumans($cluster->failoverAfterSeconds()),
            ] : null,
            'imageStorageLabel' => ClusterPageData::imageStorageLabel($cluster),
            'registryCredentialOptions' => $advanced['registryCredentialOptions'],
            'httpsKey' => $cluster->supportsIngressTls() ? [
                'isRotating' => $cluster->isRotatingIngressTlsKey(),
                'canRotate' => $canUpdate && $cluster->canRotateIngressTlsKey(),
                'summary' => ClusterPageData::httpsKeySummary($cluster),
            ] : null,
            'canRepairNetwork' => $canUpdate && $advanced['networkNeedsRepair'],
            'operations' => $advanced['operations']->map(fn (NodeOperation $operation): array => [
                'uuid' => $operation->uuid,
                ...ClusterPageData::operationSummary($operation),
                'detail' => $operation->node->name.' · '.$operation->created_at->diffForHumans(),
            ])->values()->all(),
        ];
    }
}
