<?php

namespace App\Actions\Project;

use App\Actions\Node\NotifyNodeReachability;
use App\Models\Application;
use App\Models\Environment;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Service;
use App\Services\ImageScan\ResourceScans;
use App\Services\ImageScan\VulnerabilityMarkers;
use App\Services\ProjectConfig\ConfigSyncStatus;
use App\Services\TemplateUpdateChecker;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The resource list of an environment page. The Livewire page (Livewire\Project\Resource\Index) and its Svelte version
 * (Web\Project\EnvironmentResourcesController) use this action. The caller finds the environment in the current team.
 */
class ListEnvironmentResources
{
    use AsAction;

    /** The database relations of Environment, in the order of the list. */
    public const DATABASE_TYPES = ['postgresqls', 'redis', 'mongodbs', 'mysqls', 'mariadbs', 'keydbs', 'dragonflies', 'clickhouses', 'influxdbs', 'sqlites'];

    /**
     * The resources of the environment per relation (applications, the database types, services), each sorted by name,
     * with `hrefLink` set to the page of the resource.
     *
     * @return array<string, Collection<int, mixed>>
     */
    public function handle(Environment $environment, string $projectUuid, bool $absolute = true): array
    {
        $parameters = ['project_uuid' => $projectUuid, 'environment_uuid' => $environment->uuid];
        $withLink = fn (string $route, string $key) => function ($resource) use ($route, $key, $parameters, $absolute) {
            $resource->hrefLink = route($route, [...$parameters, $key => $resource->uuid], $absolute);

            return $resource;
        };

        $resources = [
            'applications' => $environment->applications()->with(['tags' => fn ($tags) => $tags->orderBy('tags.name'), 'destination.server.settings', 'settings'])->get()
                ->sortBy('name')
                ->map($withLink('project.application.configuration', 'application_uuid')),
        ];
        foreach (self::DATABASE_TYPES as $relation) {
            $resources[$relation] = $environment->{$relation}()->with(['tags' => fn ($tags) => $tags->orderBy('tags.name'), 'destination.server.settings'])->get()
                ->sortBy('name')
                ->map($withLink('project.database.configuration', 'database_uuid'));
        }
        $resources['services'] = $environment->services()->with(['tags' => fn ($tags) => $tags->orderBy('tags.name'), 'destination.server.settings'])->get()
            ->sortBy('name')
            ->map($withLink('project.service.configuration', 'service_uuid'));

        return $resources;
    }

    /**
     * The rows that the page searches, filters, and sorts in the browser, in the order of handle().
     *
     * @param  array<string, Collection<int, mixed>>  $resources  the result of handle()
     * @param  (callable(mixed): array<string, mixed>)|null  $extra  more fields per row (the logo)
     * @param  bool  $configLinked  the result of configLinked() for the environment
     * @return list<array<string, mixed>>
     */
    public static function rows(array $resources, ?callable $extra = null, bool $configLinked = false): array
    {
        $markers = VulnerabilityMarkers::for(collect($resources)->flatten(1));
        $rows = [];
        foreach ($resources as $relation => $items) {
            [$type, $typeLabel] = match ($relation) {
                'applications' => ['application', 'Application'],
                'services' => ['service', 'Service'],
                default => ['database', 'Database'],
            };
            foreach ($items as $item) {
                $rows[] = [...self::row($item, $type, $typeLabel, $markers, $configLinked), ...($extra ? $extra($item) : [])];
            }
        }

        return $rows;
    }

    /**
     * One row of the list (the Alpine `resources` of livewire/project/resource/index.blade.php without logoHtml).
     *
     * @param  array<string, array{status: string, text: string, label: string, tooltip: ?string}>  $markers
     * @param  bool  $configLinked  the result of configLinked() for the environment: `managed` marks the resources of its coolify.json
     * @return array<string, mixed>
     */
    public static function row(mixed $item, string $type, string $typeLabel, array $markers, bool $configLinked = false): array
    {
        $restartLimitReached = method_exists($item, 'stoppedAfterRestartLimit') && $item->stoppedAfterRestartLimit();

        return [
            'uuid' => $item->uuid,
            'name' => $item->name,
            'type' => $type,
            'typeLabel' => $typeLabel,
            'updateAvailable' => $type === 'service' ? TemplateUpdateChecker::showBadge($item) : false,
            'fqdn' => $item instanceof Application ? (implode(',', $item->publicUrls()) ?: null) : ($item->fqdn ?? null),
            'description' => $item->description ?? null,
            'status' => $item->status ?? '',
            'restartLimitReached' => $restartLimitReached,
            'restartCount' => $restartLimitReached
                ? max($item->restart_count ?? 0, $item->max_restart_count ?? 0)
                : ($item->restart_count ?? 0),
            'maxRestartCount' => $item->max_restart_count ?? 0,
            'server_status' => $item->server_status ?? null,
            'hrefLink' => $item->hrefLink ?? '',
            'destination' => [
                'server' => [
                    'name' => $item->destination?->server?->name ?? 'Unknown',
                ],
            ],
            'tags' => $item->tags->map(fn ($tag) => [
                'id' => $tag->id,
                'name' => $tag->name,
            ])->values()->toArray(),
            'security' => $markers[ResourceScans::key($item)] ?? null,
            'managed' => $configLinked && filled($item->config_key ?? null),
        ];
    }

    /**
     * The rows of the cluster applications, cluster databases, and stacks of the environment, with the fields of row().
     * Their links open pages that exist only in Livewire.
     *
     * @param  (callable(NodeWorkload|NodeStack): array<string, mixed>)|null  $extra  more fields per row (the logo)
     * @return list<array<string, mixed>>
     */
    public static function clusterRows(Environment $environment, string $projectUuid, ?callable $extra = null, bool $absolute = true): array
    {
        $parameters = ['project_uuid' => $projectUuid, 'environment_uuid' => $environment->uuid];
        // A service of a stack is listed only through its stack, like the applications of a v4 service.
        $workloads = $environment->nodeWorkloads()
            ->whereNull('node_stack_id')
            ->with([
                'nodes:id,uuid,name,node_cluster_id,unreachable_notified_at',
                'nodes.cluster:id,uuid,name',
                'containers:id,node_workload_id,node_id,state,is_managed,restart_count,runtime_started_at',
                'operations' => fn ($query) => $query->latest('id')->limit(1),
                'revisions' => fn ($query) => $query->latest('id')->limit(1),
                'tags',
            ])
            ->get()
            ->sortBy('name')
            ->map(function (NodeWorkload $workload) use ($parameters, $absolute, $extra): array {
                $node = $workload->nodes->first();
                $container = $workload->containers
                    ->where('node_id', $node?->id)
                    ->where('is_managed', true)
                    ->first();
                $operationStatus = $workload->operations->first()?->status?->value;
                $status = ($node !== null && NotifyNodeReachability::isOffline($node)) ? 'server offline' : (($workload->isRunning() && $container?->isRestarting() ? 'restarting' : $container?->state) ?? match ($operationStatus) {
                    'queued', 'dispatched', 'running', 'verifying' => 'starting',
                    'failed' => 'failed',
                    null => 'not deployed',
                    default => 'unknown',
                });

                return [
                    ...self::clusterRow(
                        $workload,
                        $workload->isDatabase() ? 'cluster-database' : 'cluster-application',
                        $workload->isDatabase() ? 'Cluster database' : 'Cluster application',
                        $workload->revisions->first()?->image,
                        $status,
                        route('project.cluster-application.show', [...$parameters, 'workload_uuid' => $workload->uuid], $absolute),
                        $node?->cluster?->name ?? $node?->name,
                        (int) ($container?->restart_count ?? 0),
                    ),
                    ...($extra ? $extra($workload) : []),
                ];
            });

        // Stacks of Compose services on a cluster (decision 0023), one row for each stack.
        $stacks = $environment->nodeStacks()
            ->with(['cluster:id,name', 'tags'])
            ->orderBy('name')
            ->get()
            ->map(fn (NodeStack $stack): array => [
                ...self::clusterRow(
                    $stack,
                    'cluster-stack',
                    'Cluster stack',
                    $stack->template,
                    match ($stack->deploy_status) {
                        'queued', 'deploying' => 'starting',
                        default => $stack->statusSummary(),
                    },
                    route('project.cluster-stack.show', [...$parameters, 'stack_uuid' => $stack->uuid], $absolute),
                    $stack->cluster?->name,
                ),
                ...($extra ? $extra($stack) : []),
            ]);

        return [...$workloads->values()->all(), ...$stacks->values()->all()];
    }

    /**
     * @return array<string, mixed>
     */
    private static function clusterRow(NodeWorkload|NodeStack $item, string $type, string $typeLabel, ?string $description, string $status, string $hrefLink, ?string $targetName, int $restartCount = 0): array
    {
        return [
            'uuid' => $item->uuid,
            'name' => $item->name,
            'type' => $type,
            'typeLabel' => $typeLabel,
            'updateAvailable' => false,
            'fqdn' => null,
            'description' => $description,
            'status' => $status,
            'restartLimitReached' => false,
            'restartCount' => $restartCount,
            'maxRestartCount' => 0,
            'server_status' => null,
            'hrefLink' => $hrefLink,
            'destination' => ['server' => ['name' => $targetName ?? 'Unknown']],
            'tags' => $item->tags->map(fn ($tag): array => ['id' => $tag->id, 'name' => $tag->name])->values()->all(),
            'security' => null,
            'managed' => false,
        ];
    }

    /**
     * Whether a coolify.json manages the environment: it has a config link that is not paused.
     *
     * @param  array<string, mixed>|null  $configStatus  ConfigSyncStatus::forEnvironment() of the environment
     */
    public static function configLinked(?array $configStatus): bool
    {
        return $configStatus !== null && $configStatus['state'] !== 'paused';
    }

    /**
     * @return array<string, mixed>|null
     */
    public static function configStatus(Environment $environment): ?array
    {
        return ConfigSyncStatus::forEnvironment($environment);
    }

    /**
     * The icon of components/resource-logo.blade.php when the resource has no logo.
     */
    public static function icon(mixed $item): string
    {
        return match (true) {
            $item instanceof Application => 'browser-code',
            $item instanceof Service, $item instanceof NodeStack => 'layers',
            $item instanceof NodeWorkload => $item->isDatabase() ? 'database' : 'browser-code',
            default => 'database',
        };
    }
}
