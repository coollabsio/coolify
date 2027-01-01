<?php

namespace App\Support;

use App\Actions\Node\CreateClusterStack;
use App\Enums\NodeDatabaseType;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\Project;
use App\Services\NodeStack\NodeStackCompose;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use RuntimeException;

/**
 * The cluster targets of a new resource: which clusters and servers the user can select, what a cluster cannot run, and
 * the target of a `cluster:<uuid>` or `node:<uuid>` value. The Livewire pages (Livewire\Project\New\*,
 * Livewire\Project\Resource\Create), their Svelte version (Web\Project\ResourceCreateController), and the API use it.
 */
class ClusterTargets
{
    /** The Git resource types that can target a cluster: a public repository, and the v4 GitHub App, GitLab, Gitea, and deploy key sources. */
    public const GIT_TYPES = ['public', 'private-gh-app', 'private-gitlab-app', 'private-gitea-app', 'private-deploy-key'];

    /** Built on a cluster like a Git type, from a pasted Dockerfile. */
    public const BUILD_TYPES = [...self::GIT_TYPES, 'dockerfile'];

    /** The catalog types that a `?type=` link can reopen at their target step. */
    private const CATALOG_TYPES = ['public', 'private-deploy-key', 'private-gh-app', 'private-gitlab-app', 'private-gitea-app', 'dockerfile', 'docker-compose-empty', 'docker-image', 'postgresql', 'mysql', 'mariadb', 'redis', 'keydb', 'dragonfly', 'mongodb', 'clickhouse', 'sqlite'];

    public const TYPE_NOT_AVAILABLE = 'Not available on clusters yet.';

    public static function isCatalogType(string $type): bool
    {
        if (str_starts_with($type, 'one-click-service-')) {
            return resolve_service_template_key(str($type)->after('one-click-service-')->value()) !== null;
        }

        return in_array($type, self::CATALOG_TYPES, true);
    }

    /** Clusters run Docker images, build Git repositories and Dockerfiles, databases, and one-click services. */
    public static function runsOnClusters(string $type): bool
    {
        return in_array($type, ['docker-image', ...self::BUILD_TYPES], true) || NodeDatabaseType::tryFrom($type) !== null || str_starts_with($type, 'one-click-service-');
    }

    /** The text under the title of the target step. */
    public static function stepDescription(string $type): string
    {
        return match (true) {
            in_array($type, self::GIT_TYPES, true) => 'Build this Git repository on a cluster, or deploy it to a Docker server.',
            NodeDatabaseType::tryFrom($type) !== null => 'Run this database on a cluster server, or on a Docker server.',
            str_starts_with($type, 'one-click-service-') => 'Run this service as a stack on a cluster server, or on a Docker server.',
            $type === 'docker-image' => 'Deploy this Docker image to a cluster or a Docker server.',
            default => 'Choose the cluster or the Docker server that runs this resource.',
        };
    }

    /**
     * The clusters where the user may place resources. A cluster whose network cannot take a new
     * resource now stays in the list with no servers, so that the target step can say why.
     *
     * @return Collection<int, NodeCluster>
     */
    public static function selectable(): Collection
    {
        if (! nodesEnabled()) {
            return collect();
        }

        return NodeCluster::query()
            ->where('team_id', currentTeam()->id)
            ->whereHas('nodes', self::usableWorkers(...))
            ->with(['nodes' => fn (HasMany $query) => self::usableWorkers($query)->orderBy('name')])
            ->orderBy('name')
            ->get()
            ->map(fn (NodeCluster $cluster): NodeCluster => self::withPlaceableNodes($cluster))
            ->filter(fn (NodeCluster $cluster): bool => $cluster->nodes->isNotEmpty())
            ->map(fn (NodeCluster $cluster): NodeCluster => self::withDeployableNodes($cluster))
            ->values();
    }

    /**
     * Why the target step shows a cluster of selectable() as not selectable, or null when the type can go there.
     *
     * @param  array<string, string>  $portReasons  portConflicts() of a one-click service
     */
    public static function unavailableReason(NodeCluster $cluster, string $type, array $portReasons = []): ?string
    {
        if (! self::runsOnClusters($type)) {
            return self::TYPE_NOT_AVAILABLE;
        }
        if ($cluster->nodes->isEmpty()) {
            return self::networkNotReadyReason($cluster);
        }

        return isset($portReasons[$cluster->uuid]) ? 'Not available on this cluster. '.$portReasons[$cluster->uuid] : null;
    }

    public static function networkNotReadyReason(NodeCluster $cluster): string
    {
        return 'The cluster network is not ready ('.$cluster->networkStatusLabel().'). Try again when it is active.';
    }

    /**
     * Why each one-click service cannot run on any of the clusters (decision 0023), and the port conflicts of the others
     * by cluster UUID. A template that every cluster refuses because of its published ports gets the reason of the first cluster.
     *
     * @param  Collection<int, NodeCluster>|null  $clusters  selectable()
     * @return array{reasons: array<string, string>, portReasons: array<string, array<string, string>>}
     */
    public static function templateReasons(?Collection $clusters, ?Collection $services = null): array
    {
        if (! nodesEnabled() || $clusters === null || $clusters->isEmpty()) {
            return ['reasons' => [], 'portReasons' => []];
        }
        $services ??= get_service_templates();
        $reasons = self::templateFeatureReasons($clusters, $services);
        $portReasons = [];
        foreach (array_keys(NodeStackCompose::templatePublishedPorts($services)) as $template) {
            if (isset($reasons[$template])) {
                continue;
            }
            $conflicts = self::portConflicts($template, $clusters);
            if ($conflicts === []) {
                continue;
            }
            $portReasons[$template] = $conflicts;
            if (count($conflicts) === $clusters->count()) {
                $reasons[$template] = reset($conflicts);
            }
        }

        return ['reasons' => $reasons, 'portReasons' => $portReasons];
    }

    /**
     * templateReasons() of one one-click service type.
     *
     * @param  Collection<int, NodeCluster>  $clusters  selectable()
     * @return array{reason: ?string, portReasons: array<string, string>}
     */
    public static function serviceReasons(string $type, Collection $clusters): array
    {
        $template = (string) resolve_service_template_key(str($type)->after('one-click-service-')->value());
        $reason = self::templateFeatureReasons($clusters)[$template] ?? null;
        $portReasons = $reason === null ? self::portConflicts($template, $clusters) : [];
        if ($portReasons !== [] && count($portReasons) === $clusters->count()) {
            $reason = reset($portReasons);
        }

        return ['reason' => $reason, 'portReasons' => $portReasons];
    }

    /**
     * A template that needs a feature is offered when a listed cluster has the feature. The cluster is checked again on create.
     *
     * @param  Collection<int, NodeCluster>  $clusters
     * @return array<string, string>
     */
    private static function templateFeatureReasons(Collection $clusters, ?Collection $services = null): array
    {
        return NodeStackCompose::templateUnavailableReasons(
            $services,
            underscoreNames: $clusters->contains(fn (NodeCluster $cluster): bool => $cluster->supportsUnderscoreNames()),
            publishedPorts: $clusters->contains(fn (NodeCluster $cluster): bool => $cluster->supportsPublishedPorts()),
            containerSocket: $clusters->contains(fn (NodeCluster $cluster): bool => $cluster->supportsContainerSocket()),
            workloadUser: $clusters->contains(fn (NodeCluster $cluster): bool => $cluster->supportsWorkloadUser()),
            runtimeOptions: $clusters->contains(fn (NodeCluster $cluster): bool => $cluster->supportsRuntimeOptions()),
            isolationOptions: $clusters->contains(fn (NodeCluster $cluster): bool => $cluster->supportsIsolationOptions()),
        );
    }

    /**
     * The port conflict of a one-click service template on each cluster, by cluster UUID, with
     * the check of the create (CreateClusterStack::portConflict()). A spread stack and a stack
     * on one server use the ports of the whole cluster.
     *
     * @param  iterable<NodeCluster>  $clusters
     * @return array<string, string>
     */
    private static function portConflicts(string $template, iterable $clusters): array
    {
        $ports = NodeStackCompose::templatePublishedPorts()[$template] ?? [];
        if ($ports === []) {
            return [];
        }
        $reasons = [];
        foreach ($clusters as $cluster) {
            if (! $cluster->supportsPublishedPorts()) {
                $reasons[$cluster->uuid] = 'The service '.array_key_first($ports).' publishes ports, which needs Sentinel with network.firewall.published_ports.v1 on every server of the cluster.';

                continue;
            }
            $reason = CreateClusterStack::portConflict($cluster, $ports);
            if ($reason !== null) {
                $reasons[$cluster->uuid] = $reason;
            }
        }

        return $reasons;
    }

    /**
     * The cluster of the target step, for a type that it can run.
     *
     * @throws RuntimeException while the cluster cannot take the resource, with the text for the user
     */
    public static function choosableCluster(string $clusterUuid, string $type): NodeCluster
    {
        abort_unless(nodesEnabled(), 404);

        $cluster = NodeCluster::query()
            ->where('team_id', currentTeam()->id)
            ->where('uuid', $clusterUuid)
            ->with(['nodes' => self::usableWorkers(...)])
            ->firstOrFail();
        abort_if(self::withPlaceableNodes($cluster)->nodes->isEmpty(), 403, 'You cannot place resources on a server of this cluster.');
        if (self::withDeployableNodes($cluster)->nodes->isEmpty()) {
            throw new RuntimeException(self::networkNotReadyReason($cluster));
        }
        self::ensureRuns($cluster, $type);

        return $cluster;
    }

    /**
     * The server of the target step, for a type that its cluster can run.
     *
     * @throws RuntimeException while the server cannot take the resource, with the text for the user
     */
    public static function choosableNode(string $nodeUuid, string $type): Node
    {
        abort_unless(nodesEnabled(), 404);

        $node = self::usableWorkers(Node::query())
            ->where('team_id', currentTeam()->id)
            ->where('uuid', $nodeUuid)
            ->firstOrFail();
        abort_unless(Gate::allows('placeResource', $node), 403, 'You cannot place resources on this server.');

        $cluster = NodeCluster::query()->findOrFail($node->node_cluster_id);
        if (Node::query()->whereKey($node->id)->onDeployableClusterNetwork()->doesntExist()) {
            throw new RuntimeException(self::networkNotReadyReason($cluster));
        }
        self::ensureRuns($cluster, $type);

        return $node;
    }

    /** @throws RuntimeException */
    private static function ensureRuns(NodeCluster $cluster, string $type): void
    {
        if (! self::runsOnClusters($type)) {
            throw new RuntimeException(self::TYPE_NOT_AVAILABLE);
        }
        if (! str_starts_with($type, 'one-click-service-')) {
            return;
        }
        $clusters = self::selectable();
        $reason = $clusters->isEmpty() ? null : self::serviceReasons($type, $clusters)['reason'];
        $reason ??= self::portConflicts((string) resolve_service_template_key(str($type)->after('one-click-service-')->value()), [$cluster])[$cluster->uuid] ?? null;
        if ($reason !== null) {
            throw new RuntimeException('Not available on this cluster. '.$reason);
        }
    }

    /**
     * Cluster targets for a new cluster application: automatic placement in a cluster, or one
     * of its servers.
     *
     * @return list<array{value: string, label: string, description: ?string, disabled: bool}>
     */
    public static function options(): array
    {
        return ! nodesEnabled() ? [] : NodeCluster::query()
            ->where('team_id', currentTeam()->id)
            ->with(['nodes' => fn (HasMany $query) => self::usableWorkers($query)
                ->onDeployableClusterNetwork()
                ->orderBy('name')])
            ->orderBy('name')
            ->get()
            ->flatMap(function (NodeCluster $cluster): array {
                // Only the servers where the user may place resources, as for Docker servers.
                self::withPlaceableNodes($cluster);
                $count = $cluster->nodes->count();
                if ($count === 0 && ! $cluster->nodes()->get()->contains(fn (Node $node): bool => Gate::allows('placeResource', $node))) {
                    return [];
                }
                $ready = $cluster->acceptsNewResources() && $count > 0;

                $targets = [[
                    'value' => 'cluster:'.$cluster->uuid,
                    'label' => $cluster->name.' · Automatic placement · '.($ready
                        ? $count.' available '.str('server')->plural($count)
                        : 'not ready'),
                    'description' => $ready ? ($cluster->nodes->map(fn (Node $node): ?string => $node->cpuArchitecture())->filter()->unique()->sort()->implode(', ') ?: null) : null,
                    'disabled' => ! $ready,
                ]];
                if ($ready) {
                    foreach ($cluster->nodes as $node) {
                        $targets[] = [
                            'value' => 'node:'.$node->uuid,
                            'label' => $cluster->name.' · Server: '.$node->name,
                            // Placement checks the CPU architecture of the image (decision 0020).
                            'description' => $node->cpuArchitecture(),
                            'disabled' => false,
                        ];
                    }
                }

                return $targets;
            })
            ->values()
            ->all();
    }

    /**
     * The targets of the Docker image form: the clusters, and the Docker server of `?destination=`. With Nodes off, the
     * target is the Docker server.
     *
     * @param  array<string, mixed>  $query
     * @return array{value: string, options: list<array{value: string, label: string, description?: ?string, disabled: bool}>}
     */
    public static function imageOptions(array $query): array
    {
        $value = nodesEnabled() ? self::valueFromQuery($query) : '';
        $options = self::options();
        $destinationUuid = $query['destination'] ?? null;
        if (! is_string($destinationUuid) || $destinationUuid === '') {
            return ['value' => $value, 'options' => $options];
        }
        $destination = find_resource_destination_for_current_team($destinationUuid);
        if ($destination !== null) {
            $options[] = [
                'value' => 'destination:'.$destination->uuid,
                'label' => $destination->server->name.' · Docker server',
                'disabled' => false,
            ];
        }

        return ['value' => $value !== '' ? $value : 'destination:'.$destinationUuid, 'options' => $options];
    }

    /**
     * The target value of the page query (`?server=` wins over `?cluster=`), or an empty string.
     *
     * @param  array<string, mixed>  $query
     */
    public static function valueFromQuery(array $query): string
    {
        $node = $query['server'] ?? null;
        $cluster = $query['cluster'] ?? null;

        return is_string($node) && $node !== '' ? 'node:'.$node
            : (is_string($cluster) && $cluster !== '' ? 'cluster:'.$cluster : '');
    }

    /** @return list<string> The rules of a `cluster:` or `node:` target value. */
    public static function valueRules(): array
    {
        return ['required', 'string', 'regex:/^(cluster|node):.+$/'];
    }

    /**
     * The cluster and optional server of a `cluster:<uuid>` or `node:<uuid>` value, owned by the project team.
     *
     * @return array{0: NodeCluster, 1: ?Node}
     */
    public static function resolve(Project $project, string $value): array
    {
        [$targetType, $targetUuid] = [...explode(':', $value, 2), ''];
        $targetNode = $targetType === 'node'
            ? Node::query()
                ->where('team_id', $project->team_id)
                ->where('uuid', $targetUuid)
                ->whereNotNull('node_cluster_id')
                ->firstOrFail()
            : null;
        $cluster = $targetNode?->cluster ?? NodeCluster::query()
            ->where('team_id', $project->team_id)
            ->where('uuid', $targetUuid)
            ->firstOrFail();

        return [$cluster, $targetNode];
    }

    /**
     * @template TQuery of Builder<Node>|HasMany<Node, NodeCluster>
     *
     * @param  TQuery  $query
     * @return TQuery
     */
    private static function usableWorkers(Builder|HasMany $query): Builder|HasMany
    {
        return $query->where('is_usable', true)->whereIn('role', ['worker', 'controller-worker']);
    }

    /** Keeps only the loaded servers that pass Node::scopeOnDeployableClusterNetwork(). */
    private static function withDeployableNodes(NodeCluster $cluster): NodeCluster
    {
        $deployable = Node::query()->whereKey($cluster->nodes->modelKeys())->onDeployableClusterNetwork()->pluck('id');

        return $cluster->setRelation('nodes', $cluster->nodes->whereIn('id', $deployable)->values());
    }

    /** Keeps only the loaded servers of the cluster where the user may place resources, as for Docker servers. */
    private static function withPlaceableNodes(NodeCluster $cluster): NodeCluster
    {
        return $cluster->setRelation('nodes', $cluster->nodes->filter(fn (Node $node): bool => Gate::allows('placeResource', $node))->values());
    }
}
