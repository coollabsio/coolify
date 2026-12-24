<?php

namespace App\Support;

use App\Actions\Node\BuildNodeClusterIngressRoutes;
use App\Actions\Node\DetermineWorkloadState;
use App\Actions\Node\FetchLatestSentinelRelease;
use App\Actions\Node\ManageNodeClusterSettings;
use App\Actions\Node\UpgradeSentinel;
use App\Enums\NodeImageStorage;
use App\Enums\NodeWorkloadState;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeFirewallRule;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\RegistryCredential;
use App\Models\User;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Collection;

/**
 * What the cluster pages show, for Livewire\NodeCluster\Show and the Svelte pages (ClusterPageController).
 */
final class ClusterPageData
{
    public function __construct(private NodeCluster $cluster, private User $user) {}

    /**
     * The saved values of the settings forms (the properties of Livewire\NodeCluster\Show).
     *
     * @return array{name: string, description: string, cidr: string, wireguardInterface: string, wireguardPort: int, cpuPressureThreshold: int, memoryPressureThreshold: int, diskPressureThreshold: int, resourceStaleAfterMinutes: int, failoverDelaySeconds: int, isFailoverPaused: bool, imageStorage: string, imageRepository: string, imageRegistryCredentialUuid: string}
     */
    public function formValues(): array
    {
        return [
            'name' => $this->cluster->name,
            'description' => $this->cluster->description ?? '',
            'cidr' => $this->cluster->cidr,
            'wireguardInterface' => $this->cluster->wireguard_interface,
            'wireguardPort' => $this->cluster->wireguard_port,
            'cpuPressureThreshold' => $this->cluster->cpu_pressure_threshold,
            'memoryPressureThreshold' => $this->cluster->memory_pressure_threshold,
            'diskPressureThreshold' => $this->cluster->disk_pressure_threshold,
            'resourceStaleAfterMinutes' => $this->cluster->resource_stale_after_minutes,
            'failoverDelaySeconds' => $this->cluster->failover_delay_seconds,
            'isFailoverPaused' => $this->cluster->is_failover_paused,
            // Builds stay on the servers until the user selects an external registry (decision 0030).
            'imageStorage' => $this->cluster->image_storage?->value ?? NodeImageStorage::LOCAL->value,
            'imageRepository' => (string) $this->cluster->image_repository,
            'imageRegistryCredentialUuid' => (string) $this->cluster->imageRegistryCredential?->uuid,
        ];
    }

    /** @return array{nodesCount: int, readyNodesCount: int} */
    public function general(): array
    {
        return [
            'nodesCount' => $this->cluster->nodes()->count(),
            'readyNodesCount' => $this->cluster->nodes()->where('is_usable', true)->count(),
        ];
    }

    /**
     * Cluster applications with their project, servers, domains, and observed state.
     *
     * @return array{resources: list<array{uuid: string, name: string, href: ?string, project: ?string, environment: ?string, image: ?string, servers: list<string>, domains: list<string>, status: string, statusType: string}>, resourcesTotal: int}
     */
    public function resources(string $search): array
    {
        $workloads = $this->meshWorkloads()
            ->with([
                'environment.project',
                'revisions' => fn ($query) => $query->latest('id'),
                'nodes' => fn ($query) => $query->where('nodes.node_cluster_id', $this->cluster->id)->orderBy('name'),
            ])
            ->orderBy('name')
            ->get();
        $search = mb_strtolower(trim($search));
        $resources = $workloads
            ->map(function (NodeWorkload $workload): array {
                $states = $workload->nodes->map(fn (Node $node) => DetermineWorkloadState::run($node, $workload, (int) $node->pivot->instance));
                $state = $states->first(fn (NodeWorkloadState $state): bool => $state !== NodeWorkloadState::RUNNING)
                    ?? $states->first()
                    ?? NodeWorkloadState::UNKNOWN;
                $project = $workload->environment?->project;

                return [
                    'uuid' => $workload->uuid,
                    'name' => $workload->name,
                    'href' => $project ? route('project.cluster-application.show', [
                        'project_uuid' => $project->uuid,
                        'environment_uuid' => $workload->environment->uuid,
                        'workload_uuid' => $workload->uuid,
                    ]) : null,
                    'project' => $project?->name,
                    'environment' => $workload->environment?->name,
                    'image' => $workload->revisions->first()?->image,
                    'servers' => $workload->nodes->pluck('name')->unique()->values()->all(),
                    'domains' => $workload->hasIngressRoutes() ? array_values($workload->domains) : [],
                    'status' => str($state->value)->title()->toString(),
                    'statusType' => $state->badgeType(),
                ];
            })
            ->filter(fn (array $resource): bool => $search === '' || collect([$resource['name'], $resource['project'], $resource['environment'], $resource['image'], ...$resource['servers'], ...$resource['domains']])
                ->contains(fn (?string $value): bool => str_contains(mb_strtolower((string) $value), $search)))
            ->values()
            ->all();

        return ['resources' => $resources, 'resourcesTotal' => $workloads->count()];
    }

    /**
     * @return array{nodes: Collection<int, Node>, routedWorkloadsCount: int, sentinelRelease: array{version: string, digest: string, image: string}|null, sentinelUpgradeNodes: Collection<int, Node>, sentinelUpgradeRunning: bool, sentinelUpgradeLog: Collection<int, NodeOperation>, availableNodes: Collection<int, Node>}
     */
    public function servers(): array
    {
        $sentinelRelease = FetchLatestSentinelRelease::run();

        return [
            'nodes' => $this->clusterNodes()->get(),
            // The turn off confirmation of ingress names the applications whose domains it serves.
            'routedWorkloadsCount' => $this->user->can('update', $this->cluster) ? BuildNodeClusterIngressRoutes::routedWorkloads($this->cluster)->count() : 0,
            'sentinelRelease' => $sentinelRelease,
            'sentinelUpgradeNodes' => UpgradeSentinel::clusterNodesToUpgrade($this->cluster, $sentinelRelease),
            'sentinelUpgradeRunning' => UpgradeSentinel::clusterUpgradeIsActive($this->cluster),
            'sentinelUpgradeLog' => UpgradeSentinel::clusterOperations($this->cluster)
                ->with(['node', 'requestedBy'])
                ->latest('id')
                ->limit(10)
                ->get(),
            'availableNodes' => $this->user->can('update', $this->cluster)
                ? Node::query()->where('team_id', $this->cluster->team_id)->whereNull('node_cluster_id')->orderBy('name')->get()
                : collect(),
        ];
    }

    /**
     * Sentinel applies ingress, network, and builder changes later, so the page polls until every row is settled.
     *
     * @param  Collection<int, Node>  $nodes
     */
    public static function hasPendingNodes(NodeCluster $cluster, Collection $nodes, bool $clusterRunsBuilds): bool
    {
        return $nodes->contains(fn (Node $node): bool => $cluster->nodeNetworkState($node) === 'pending'
            || $cluster->nodeIngressState($node) === 'pending'
            || self::nodeBuildState($node, $clusterRunsBuilds) === 'pending');
    }

    /**
     * @return 'off'|'error'|'active'|'pending'|'ready'
     */
    public static function nodeBuildState(Node $node, bool $clusterRunsBuilds): string
    {
        return match (true) {
            ! $node->canBuild() => 'off',
            filled(data_get($node->metadata, 'build_error')) => 'error',
            (bool) data_get($node->metadata, 'builder_running') => 'active',
            $clusterRunsBuilds => 'pending',
            default => 'ready',
        };
    }

    /**
     * The badge of a row of the Sentinel upgrade log.
     *
     * @return array{0: string, 1: 'success'|'warning'|'error'}
     */
    public static function upgradeBadge(NodeOperation $operation): array
    {
        return match (true) {
            $operation->status->value === 'running' => ['Installing', 'warning'],
            $operation->status->value === 'verifying' => ['Waiting for reconnect', 'warning'],
            $operation->status->value === 'succeeded' => ['Upgraded', 'success'],
            data_get($operation->result, 'rolled_back') === true => ['Rolled back', 'error'],
            $operation->status->isFinal() => ['Failed', 'error'],
            default => ['Starting', 'warning'],
        };
    }

    /**
     * @return array{nodes: Collection<int, Node>, workloads: Collection<int, NodeWorkload>, firewallRules: Collection<int, NodeFirewallRule>, firewallCanvasNodes: Collection<int, array<string, string>>, firewallCanvasRules: list<array<string, mixed>>}
     */
    public function firewall(): array
    {
        $nodes = $this->clusterNodes()->get();
        $workloads = $this->meshWorkloads()->orderBy('name')->get();
        $firewallRules = $this->firewallRules();
        $firewallCanvasNodes = $nodes->map(fn (Node $node): array => [
            'id' => 'node:'.$node->uuid,
            'type' => 'node',
            'uuid' => $node->uuid,
            'name' => $node->name,
            'subtitle' => $node->wireguard_ip ?? 'Server',
            'status' => $node->is_usable ? 'Ready' : 'Not ready',
        ])->concat($workloads->map(fn (NodeWorkload $workload): array => [
            'id' => 'workload:'.$workload->uuid,
            'type' => 'workload',
            'uuid' => $workload->uuid,
            'name' => $workload->name,
            'subtitle' => $workload->internal_dns_name
                ? $workload->internal_dns_name.'.default.coolify.internal'
                : 'Internal DNS pending',
            'status' => str($workload->desired_state->value)->title()->toString(),
        ]))->values();
        $firewallCanvasRules = $this->firewallCanvasRules($firewallRules);

        return compact('nodes', 'workloads', 'firewallRules', 'firewallCanvasNodes', 'firewallCanvasRules');
    }

    /**
     * The user rules, plus one read-only rule from each ingress Node to each domain port of an application, which the
     * cluster network allows for its domain (decision 0005).
     *
     * @param  Collection<int, NodeFirewallRule>|null  $firewallRules  Null reads the current rules.
     * @return list<array{uuid: string, sourceType: string, sourceUuid: string|null, destinationUuid: string, protocol: string, port: int, managed: bool}>
     */
    public function firewallCanvasRules(?Collection $firewallRules = null): array
    {
        $firewallRules ??= $this->firewallRules();
        $ingressNodes = $this->clusterNodes()->where('is_ingress', true)->pluck('uuid');
        $ingressRules = $this->meshWorkloads()->whereNotNull('domain_routes')->orderBy('name')->get()
            ->flatMap(fn (NodeWorkload $workload) => $ingressNodes->crossJoin($workload->domainPorts())
                ->map(fn (array $rule): array => [
                    'uuid' => "ingress:{$rule[0]}:{$workload->uuid}:{$rule[1]}",
                    'sourceType' => 'node',
                    'sourceUuid' => $rule[0],
                    'destinationUuid' => $workload->uuid,
                    'protocol' => 'tcp',
                    'port' => $rule[1],
                    'managed' => true,
                ]));

        return $firewallRules->map(fn (NodeFirewallRule $rule): array => [
            'uuid' => $rule->uuid,
            'sourceType' => $rule->sourceNode !== null ? 'node' : 'workload',
            'sourceUuid' => $rule->sourceNode?->uuid ?? $rule->sourceWorkload?->uuid,
            'destinationUuid' => $rule->destinationWorkload->uuid,
            'protocol' => $rule->protocol,
            'port' => $rule->port,
            'managed' => false,
        ])->concat($ingressRules)->values()->all();
    }

    /**
     * The rules that Coolify adds on every server ("System rules").
     *
     * @return array<string, string>
     */
    public static function systemFirewallRules(NodeCluster $cluster): array
    {
        return [
            'WireGuard' => 'UDP / '.$cluster->wireguard_port,
            'Corrosion gossip' => 'UDP / 8787',
            'Corrosion local API' => 'TCP / 8080',
            'Application DNS' => 'TCP + UDP / 53',
            'Established connections' => 'Stateful',
            'Other mesh traffic' => 'Denied',
        ];
    }

    /**
     * The sources of a new application rule: the servers and the applications of the cluster.
     *
     * @param  Collection<int, Node>  $nodes
     * @param  Collection<int, NodeWorkload>  $workloads
     * @return list<array{value: string, label: string, header?: bool}>
     */
    public static function firewallSourceOptions(Collection $nodes, Collection $workloads): array
    {
        return [
            ['value' => '__group_nodes', 'label' => 'Servers', 'header' => true],
            ...$nodes->map(fn (Node $node): array => ['value' => 'node:'.$node->uuid, 'label' => $node->name])->all(),
            ['value' => '__group_workloads', 'label' => 'Applications', 'header' => true],
            ...$workloads->map(fn (NodeWorkload $workload): array => ['value' => 'workload:'.$workload->uuid, 'label' => $workload->name])->all(),
        ];
    }

    /**
     * @return array{registryCredentialOptions: list<array{value: string, label: string, description: string}>, networkNeedsRepair: bool, operations: Collection<int, NodeOperation>}
     */
    public function advanced(): array
    {
        return [
            'registryCredentialOptions' => RegistryCredential::query()
                ->where('team_id', $this->cluster->team_id)
                // A user who cannot change the storage gets only the selected credential, not every login of the team.
                ->when(! $this->user->can('update', $this->cluster), fn ($query) => $query->whereKey($this->cluster->image_registry_credential_id ?? -1))
                ->orderBy('name')
                ->get()
                ->map(fn (RegistryCredential $credential): array => [
                    'value' => $credential->uuid,
                    'label' => $credential->name,
                    'description' => $credential->registry.' · '.$credential->username,
                ])
                ->prepend(['value' => '', 'label' => 'None', 'description' => 'A registry without a login'])
                ->values()
                ->all(),
            'networkNeedsRepair' => $this->cluster->needsNetworkRepair(),
            'operations' => NodeOperation::query()
                ->with('node')
                ->whereHas('node', fn ($query) => $query->where('team_id', $this->cluster->team_id)->where('node_cluster_id', $this->cluster->id))
                ->userFacing()
                ->latest('id')
                ->limit(10)
                ->get(),
        ];
    }

    /**
     * A recent network operation of the Troubleshooting section.
     *
     * @return array{title: string, status: string, statusType: 'success'|'warning'|'error'|'neutral'}
     */
    public static function operationSummary(NodeOperation $operation): array
    {
        return [
            'title' => str($operation->command_type)->replace('.v1', '')->replace('.', ' ')->title()->toString(),
            'status' => str($operation->status->value)->replace('_', ' ')->title()->toString(),
            'statusType' => match ($operation->status->value) {
                'succeeded' => 'success',
                'failed', 'timed_out' => 'error',
                'cancelled' => 'neutral',
                default => 'warning',
            },
        ];
    }

    /** Where the images of the cluster are stored now ("Now: ..."). */
    public static function imageStorageLabel(NodeCluster $cluster): string
    {
        return match ($cluster->imageStorage()) {
            NodeImageStorage::EXTERNAL => 'External registry ('.$cluster->image_repository.')',
            NodeImageStorage::LOCAL => 'On the servers',
            null => (string) $cluster->localImageStorageError(),
        };
    }

    /** The state of the HTTPS key of the cluster in one sentence. */
    public static function httpsKeySummary(NodeCluster $cluster): string
    {
        return match (true) {
            $cluster->isRotatingIngressTlsKey() => 'A rotation is in progress. The certificate issuer is encrypting the certificate keys again with the new key.',
            blank($cluster->ingress_tls_key) => 'Coolify creates the key at the next network sync.',
            ! $cluster->canRotateIngressTlsKey() => 'Rotation needs a Sentinel version with key rotation on every ingress server. Upgrade Sentinel on the cluster first.',
            default => 'The key is in use. Rotation takes effect without downtime.',
        };
    }

    /** @return Collection<int, NodeFirewallRule> */
    private function firewallRules(): Collection
    {
        return NodeFirewallRule::query()
            ->with(['sourceWorkload', 'sourceNode', 'destinationWorkload'])
            ->where('node_cluster_id', $this->cluster->id)
            ->orderBy('id')
            ->get();
    }

    private function clusterNodes(): Builder
    {
        return Node::query()->where('team_id', $this->cluster->team_id)->where('node_cluster_id', $this->cluster->id)->orderBy('name');
    }

    private function meshWorkloads(): Builder
    {
        return ManageNodeClusterSettings::meshWorkloads($this->cluster);
    }
}
