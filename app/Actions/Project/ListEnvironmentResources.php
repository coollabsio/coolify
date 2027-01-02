<?php

namespace App\Actions\Project;

use App\Models\Application;
use App\Models\Environment;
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
            $item instanceof Service => 'layers',
            default => 'database',
        };
    }
}
