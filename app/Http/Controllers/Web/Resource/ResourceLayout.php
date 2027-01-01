<?php

namespace App\Http\Controllers\Web\Resource;

use App\Enums\ApplicationRecommendation;
use App\Models\Application;
use App\Models\NodeStack;
use App\Models\Service;
use App\Services\ImageScan\SecurityStatus;
use App\Services\TemplateUpdateChecker;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;

/**
 * The `layout` prop of pages/Resource/Configuration.svelte (components/resource/ResourceLayout.svelte): the Svelte
 * version of the configuration sidebars (components/{application,database,service}/configuration-sidebar.blade.php),
 * of the headings (livewire/project/{application,database,service}/heading.blade.php), of the configuration checker,
 * and of the resource switcher of components/top-breadcrumb.blade.php. The state that changes without a page load
 * is in ResourceLive (`live` in the layout, and the JSON of ResourceLayoutController::status()).
 */
final class ResourceLayout
{
    /**
     * @return array<string, mixed>
     */
    public static function props(ConfigurationResource $resolved, Request $request, string $routeName): array
    {
        if ($resolved->isCluster()) {
            return ClusterResourceLayout::props($resolved, $request, $routeName);
        }

        $resource = $resolved->resource;
        $parameters = $resolved->routeParameters();
        $menu = self::menu($resolved, $request, $routeName);
        $layoutParameters = ['type' => $resolved->type, 'uuid' => $resource->uuid];

        return [
            'type' => $resolved->type,
            'uuid' => $resource->uuid,
            'name' => (string) $resource->name,
            'menu' => $menu,
            'searchItems' => self::searchItems($menu),
            'canDeploy' => Gate::allows('deploy', $resource),
            'canUpdate' => Gate::allows('update', $resource),
            'canStop' => $resource instanceof Service ? Gate::allows('stop', $resource) : Gate::allows('deploy', $resource),
            'live' => ResourceLive::props($resolved, $request),
            // components/project-config/hud-chip.blade.php of the headings: the resource is managed by coolify.json.
            'configLink' => ConfigLinkProps::of($resource),
            // livewire:project.service.template-update-banner of service/configuration.blade.php (not on the Template page).
            'templateUpdate' => $resource instanceof Service && $routeName !== 'project.service.template' && TemplateUpdateChecker::showBadge($resource) ? [
                'label' => str($resource->service_type)->headline()->value(),
                'href' => route('project.service.template', $parameters, absolute: false),
                'dismiss' => route('project.service.template.dismiss', $parameters, absolute: false),
            ] : null,
            // The confirmation texts of the headings (lang/en.json).
            'texts' => [
                'dockerCleanup' => __('resource.docker_cleanup'),
                'nonPersistent' => __('resource.non_persistent'),
                'serviceStop' => __('service.stop'),
                'nixpacksDeprecated' => (string) config('deprecations.nixpacks'),
            ],
            'urls' => [
                'status' => route('resource.layout.status', $layoutParameters, absolute: false),
                'check' => route('resource.layout.check', $layoutParameters, absolute: false),
                'star' => route('resource.layout.star', $layoutParameters, absolute: false),
                'action' => route('resource.layout.action', [...$layoutParameters, 'action' => '__action__'], absolute: false),
                'activity' => str(route('resource.layout.status', $layoutParameters, absolute: false))->beforeLast('/status')->append('/activity')->value(),
                'healthcheck' => $resolved->type === 'service' ? null : route("project.{$resolved->type}.healthcheck", $parameters, absolute: false),
                'environmentVariables' => route("project.{$resolved->type}.environment-variables", $parameters, absolute: false),
                'configuration' => route("project.{$resolved->type}.configuration", $parameters, absolute: false),
            ],
        ];
    }

    /**
     * The project, environment, and resource switchers of components/top-breadcrumb.blade.php.
     *
     * @return array{context: null, switchers: list<array<string, mixed>>}
     */
    public static function breadcrumbs(ConfigurationResource $resolved): array
    {
        $team = currentTeam();
        $project = $resolved->project;
        $environment = $resolved->environment;
        $projects = $team?->projects()->orderBy('id')->get() ?? collect([$project]);
        $environments = $project->environments()->get();
        $current = $resolved->isCluster() ? ClusterResourceLayout::breadcrumbResource($resolved) : $resolved->resource;
        $clusterRoute = fn (string $type, string $parameter, string $uuid): string => route("project.{$type}.show", [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $environment->uuid,
            $parameter => $uuid,
        ], absolute: false);

        $resources = collect()
            ->concat($environment->applications->map(fn ($application) => ['type' => 'application', 'resource' => $application]))
            ->concat($environment->databases()->map(fn ($database) => ['type' => 'database', 'resource' => $database]))
            ->concat($environment->services->map(fn ($service) => ['type' => 'service', 'resource' => $service]))
            ->concat($environment->nodeWorkloads->whereNull('node_stack_id')->map(fn ($workload) => ['type' => 'cluster-application', 'resource' => $workload]))
            ->concat(NodeStack::query()->where('environment_id', $environment->id)->get()->map(fn ($stack) => ['type' => 'cluster-stack', 'resource' => $stack]))
            ->sortBy(fn (array $item) => strtolower((string) $item['resource']->name))
            ->map(fn (array $item): array => [
                'label' => (string) $item['resource']->name,
                'uuid' => $item['resource']->uuid,
                'href' => match ($item['type']) {
                    'cluster-application' => $clusterRoute('cluster-application', 'workload_uuid', $item['resource']->uuid),
                    'cluster-stack' => $clusterRoute('cluster-stack', 'stack_uuid', $item['resource']->uuid),
                    default => route("project.{$item['type']}.configuration", [
                        'project_uuid' => $project->uuid,
                        'environment_uuid' => $environment->uuid,
                        "{$item['type']}_uuid" => $item['resource']->uuid,
                    ], absolute: false),
                },
                'active' => $item['resource']->uuid === $current->uuid,
            ])
            ->values()
            ->all();

        return [
            'context' => null,
            'switchers' => [
                [
                    'title' => 'Projects',
                    'label' => $project->name,
                    'uuid' => $project->uuid,
                    'items' => $projects->map(fn ($item): array => [
                        'label' => $item->name,
                        'uuid' => $item->uuid,
                        'href' => route('project.show', ['project_uuid' => $item->uuid], absolute: false),
                        'active' => $item->uuid === $project->uuid,
                    ])->values()->all(),
                    'status' => null,
                ],
                [
                    'title' => 'Environments',
                    'label' => $environment->name,
                    'uuid' => $environment->uuid,
                    'items' => $environments->map(fn ($item): array => [
                        'label' => $item->name,
                        'uuid' => $item->uuid,
                        'href' => route('project.resource.index', ['project_uuid' => $project->uuid, 'environment_uuid' => $item->uuid], absolute: false),
                        'active' => $item->uuid === $environment->uuid,
                    ])->values()->all(),
                    'status' => null,
                    'variant' => 'plain',
                ],
                [
                    'title' => 'Resources',
                    'label' => (string) $current->name,
                    'uuid' => $current->uuid,
                    'items' => $resources,
                    'status' => null,
                    // components/resource/ResourceLayout.svelte teleports the status and the star into this slot.
                    'metaSlot' => 'resource-breadcrumb-meta',
                ],
            ],
        ];
    }

    /**
     * The sidebar of the resource type, grouped. `key` is the route name.
     *
     * @return list<array{group: string, items: list<array<string, mixed>>}>
     */
    private static function menu(ConfigurationResource $resolved, Request $request, string $routeName): array
    {
        $resource = $resolved->resource;
        $parameters = $resolved->routeParameters();
        $canAccessTerminal = $request->user()?->can('canAccessTerminal') ?? false;
        $security = SecurityStatus::stored($resource)->status->value;

        [$items, $groups, $pageSections] = match ($resolved->type) {
            'application' => self::applicationMenu($resource, $routeName, $canAccessTerminal, $security),
            'database' => self::databaseMenu($resource, $routeName, $canAccessTerminal, $security),
            'service' => self::serviceMenu($resource, $routeName, $canAccessTerminal, $security),
        };

        // configuration-sidebar.blade.php: an archive site hides the pages that do not apply to it.
        $items = collect($items)
            ->filter(fn (array $item): bool => ($item['visible'] ?? true) && (! $resource instanceof Application || $resource->hasConfigurationPage($item['route'])))
            ->keyBy('label');

        return collect($groups)
            ->map(fn (array $labels, string $group): array => [
                'group' => $group,
                'items' => collect($labels)
                    ->map(fn (string $label) => $items->get($label))
                    ->filter()
                    ->map(fn (array $item): array => [
                        'key' => $item['route'],
                        'label' => $item['label'],
                        'href' => route($item['route'], $parameters, absolute: false),
                        'icon' => $item['icon'],
                        'active' => $item['active'] ?? $routeName === $item['route'],
                        'navigate' => $item['navigate'] ?? true,
                        'experimental' => $item['label'] === 'Files',
                        'security' => $item['security'] ?? null,
                        'badge' => $item['badge'] ?? null,
                        'attention' => $item['attention'] ?? null,
                        'sections' => array_values($pageSections[$item['route']] ?? []),
                    ])
                    ->values()
                    ->all(),
            ])
            ->filter(fn (array $group): bool => $group['items'] !== [])
            ->values()
            ->all();
    }

    /**
     * components/application/configuration-sidebar.blade.php.
     *
     * @return array{0: list<array<string, mixed>>, 1: array<string, list<string>>, 2: array<string, list<array{id: string, label: string}>>}
     */
    private static function applicationMenu(Application $application, string $routeName, bool $canAccessTerminal, string $security): array
    {
        $isSwarm = (bool) $application->destination?->server?->isSwarm();
        $items = [
            ['label' => 'General', 'route' => 'project.application.configuration', 'icon' => 'settings', 'attention' => self::recommendationsAttention($application)],
            ['label' => 'Domains', 'route' => 'project.application.domains', 'icon' => 'globe'],
            ['label' => 'Advanced', 'route' => 'project.application.advanced', 'icon' => 'grid'],
            ['label' => 'Swarm', 'route' => 'project.application.swarm', 'icon' => 'destinations', 'visible' => $isSwarm],
            ['label' => 'Environment Variables', 'route' => 'project.application.environment-variables', 'icon' => 'variables'],
            ['label' => 'Persistent Storage', 'route' => 'project.application.persistent-storage', 'icon' => 'storages'],
            ['label' => 'Backups', 'route' => 'project.application.backup.index', 'icon' => 'database', 'active' => str_starts_with($routeName, 'project.application.backup')],
            ['label' => 'Terminal', 'route' => 'project.application.command', 'icon' => 'browser-terminal', 'visible' => ! $isSwarm && $canAccessTerminal],
            ['label' => 'Files', 'route' => 'project.application.files', 'icon' => 'folder', 'visible' => ! $isSwarm && $canAccessTerminal],
            ['label' => 'Deployment Logs', 'route' => 'project.application.deployment.index', 'icon' => 'time-back', 'active' => str_starts_with($routeName, 'project.application.deployment'), 'badge' => 'deployment'],
            ['label' => 'Runtime Logs', 'route' => 'project.application.logs', 'icon' => 'unordered-list'],
            ['label' => 'Git Source', 'route' => 'project.application.source', 'icon' => 'sources', 'visible' => $application->git_based()],
            ['label' => 'Scaling', 'route' => 'project.application.scaling', 'icon' => 'layers', 'badge' => 'servers'],
            ['label' => 'Scheduled Tasks', 'route' => 'project.application.scheduled-tasks.show', 'icon' => 'calendar', 'active' => str_starts_with($routeName, 'project.application.scheduled-tasks')],
            ['label' => 'Webhooks', 'route' => 'project.application.webhooks', 'icon' => 'webhook'],
            ['label' => 'Preview Deployments', 'route' => 'project.application.preview-deployments', 'icon' => 'eye', 'visible' => $application->git_based() || $application->build_pack === 'dockerimage'],
            ['label' => 'Healthcheck', 'route' => 'project.application.healthcheck', 'icon' => 'feedback', 'visible' => $application->build_pack !== 'dockercompose'],
            ['label' => 'Rollback', 'route' => 'project.application.rollback', 'icon' => 'time-back'],
            ['label' => 'Resource Limits', 'route' => 'project.application.resource-limits', 'icon' => 'cpu', 'visible' => $application->build_pack !== 'dockercompose'],
            ['label' => 'Resource Operations', 'route' => 'project.application.resource-operations', 'icon' => 'server-update'],
            ['label' => 'Maintenance Mode', 'route' => 'project.application.maintenance', 'icon' => 'bandage'],
            ['label' => 'Metrics', 'route' => 'project.application.metrics', 'icon' => 'graph'],
            ['label' => 'Analytics', 'route' => 'project.application.analytics', 'icon' => 'analytics'],
            ['label' => 'Security', 'route' => 'project.application.vulnerabilities', 'icon' => 'shield-alert', 'security' => $security],
            ['label' => 'Tags', 'route' => 'project.application.tags', 'icon' => 'tags'],
            ['label' => 'Danger Zone', 'route' => 'project.application.danger', 'icon' => 'danger'],
        ];
        $groups = [
            'Settings' => ['General', 'Scaling', 'Domains', 'Environment Variables', 'Persistent Storage', 'Advanced', 'Swarm', 'Healthcheck'],
            'Observe & troubleshoot' => ['Runtime Logs', 'Deployment Logs', 'Terminal', 'Files', 'Metrics', 'Analytics', 'Security'],
            'Deploy' => ['Git Source', 'Preview Deployments'],
            'Automation' => ['Scheduled Tasks', 'Webhooks', 'Backups'],
            'Operations' => ['Resource Operations', 'Maintenance Mode', 'Resource Limits', 'Rollback', 'Tags'],
            'Danger Zone' => ['Danger Zone'],
        ];
        $isComposeApp = $application->build_pack === 'dockercompose';
        $hasApplicationDomain = $isComposeApp
            ? collect(json_decode($application->docker_compose_domains ?? '', true) ?: [])->contains(fn ($serviceDomain) => filled(data_get($serviceDomain, 'domain')))
            : filled($application->fqdn);
        $pageSections = [
            'project.application.configuration' => array_values(array_filter([
                ApplicationRecommendation::openFor($application)->isNotEmpty() || ApplicationRecommendation::dismissedFor($application)->isNotEmpty()
                    ? ['id' => 'recommendations-section', 'label' => 'Recommendations'] : null,
                ['id' => 'application-details-section', 'label' => 'Application details'],
                ['id' => 'access-section', 'label' => 'Access'],
                ['id' => 'build-pipeline-section', 'label' => 'Build & deploy'],
                $isComposeApp ? null : ['id' => 'container-section', 'label' => 'Container'],
            ])),
            'project.application.domains' => array_values(array_filter([
                ['id' => 'domains-section', 'label' => 'Domains'],
                $hasApplicationDomain && $application->settings->is_container_label_readonly_enabled
                    ? ['id' => 'domain-redirects-section', 'label' => 'Redirects'] : null,
                $hasApplicationDomain ? ['id' => 'application-ingress-options', 'label' => 'Ingress options'] : null,
            ])),
            'project.application.advanced' => [
                ['id' => 'advanced-build-section', 'label' => 'Build & deploy'],
                ['id' => 'advanced-container-section', 'label' => 'Container'],
            ],
            'project.application.webhooks' => [
                ['id' => 'deploy-webhook-section', 'label' => 'Deploy webhook'],
                ['id' => 'manual-git-webhooks-section', 'label' => 'Manual Git webhooks'],
            ],
            'project.application.preview-deployments' => array_values(array_filter([
                ['id' => 'preview-template-section', 'label' => 'URL template'],
                $application->build_pack === 'dockerimage' ? ['id' => 'manual-preview-section', 'label' => 'Manual preview'] : null,
                ['id' => 'preview-deployments-section', 'label' => 'Deployments'],
            ])),
            'project.application.resource-operations' => [
                ['id' => 'clone-resource-section', 'label' => 'Clone resource'],
                ['id' => 'move-resource-section', 'label' => 'Move resource'],
            ],
        ];

        return [$items, $groups, $pageSections];
    }

    /**
     * The attention mark of the General item of components/application/configuration-sidebar.blade.php.
     */
    private static function recommendationsAttention(Application $application): ?string
    {
        $count = ApplicationRecommendation::openFor($application)->count();

        return $count > 0 ? $count.' '.str('recommendation')->plural($count) : null;
    }

    /**
     * components/database/configuration-sidebar.blade.php.
     *
     * @return array{0: list<array<string, mixed>>, 1: array<string, list<string>>, 2: array<string, list<array{id: string, label: string}>>}
     */
    private static function databaseMenu($database, string $routeName, bool $canAccessTerminal, string $security): array
    {
        $items = [
            ['label' => 'General', 'route' => 'project.database.configuration', 'icon' => 'settings'],
            ['label' => 'Environment Variables', 'route' => 'project.database.environment-variables', 'icon' => 'variables'],
            ['label' => 'Persistent Storage', 'route' => 'project.database.persistent-storage', 'icon' => 'storages'],
            ['label' => 'Backups', 'route' => 'project.database.backup.index', 'icon' => 'database', 'visible' => $database->isBackupSolutionAvailable(), 'active' => str_starts_with($routeName, 'project.database.backup')],
            ['label' => 'Servers', 'route' => 'project.database.servers', 'icon' => 'servers'],
            ['label' => 'Runtime Logs', 'route' => 'project.database.logs', 'icon' => 'unordered-list'],
            ['label' => 'Terminal', 'route' => 'project.database.command', 'icon' => 'browser-terminal', 'visible' => $canAccessTerminal],
            ['label' => 'Files', 'route' => 'project.database.files', 'icon' => 'folder', 'visible' => $canAccessTerminal],
            ['label' => 'Webhooks', 'route' => 'project.database.webhooks', 'icon' => 'webhook'],
            ['label' => 'Healthcheck', 'route' => 'project.database.healthcheck', 'icon' => 'feedback'],
            ['label' => 'Resource Limits', 'route' => 'project.database.resource-limits', 'icon' => 'cpu'],
            ['label' => 'Resource Operations', 'route' => 'project.database.resource-operations', 'icon' => 'server-update'],
            ['label' => 'Metrics', 'route' => 'project.database.metrics', 'icon' => 'graph'],
            ['label' => 'Security', 'route' => 'project.database.vulnerabilities', 'icon' => 'shield-alert', 'security' => $security],
            ['label' => 'Tags', 'route' => 'project.database.tags', 'icon' => 'tags'],
            ['label' => 'Danger Zone', 'route' => 'project.database.danger', 'icon' => 'danger'],
        ];
        $groups = [
            'Settings' => ['General', 'Environment Variables', 'Persistent Storage', 'Healthcheck'],
            'Observe & troubleshoot' => ['Runtime Logs', 'Terminal', 'Files', 'Metrics', 'Security'],
            'Deploy' => ['Servers'],
            'Automation' => ['Webhooks', 'Backups'],
            'Operations' => ['Resource Operations', 'Resource Limits', 'Tags'],
            'Danger Zone' => ['Danger Zone'],
        ];
        $pageSections = [
            'project.database.configuration' => array_values(array_filter([
                ['id' => 'database-details-section', 'label' => 'Database details'],
                $database->type() === 'standalone-sqlite' ? null : ['id' => 'access-section', 'label' => 'Access'],
                ['id' => 'container-section', 'label' => 'Container'],
                $database->type() === 'standalone-postgresql' ? ['id' => 'initialization-scripts-section', 'label' => 'Initialization scripts'] : null,
            ])),
        ];

        return [$items, $groups, $pageSections];
    }

    /**
     * components/service/configuration-sidebar.blade.php. The service pages have no in-page sections.
     *
     * @return array{0: list<array<string, mixed>>, 1: array<string, list<string>>, 2: array<string, list<array{id: string, label: string}>>}
     */
    private static function serviceMenu(Service $service, string $routeName, bool $canAccessTerminal, string $security): array
    {
        $items = [
            ['label' => 'General', 'route' => 'project.service.configuration', 'icon' => 'settings'],
            ['label' => 'Template', 'route' => 'project.service.template', 'icon' => 'server-update', 'visible' => filled($service->service_type),
                'attention' => TemplateUpdateChecker::showBadge($service) ? 'Template update available' : null],
            ['label' => 'Domains', 'route' => 'project.service.domains', 'icon' => 'globe'],
            ['label' => 'Environment Variables', 'route' => 'project.service.environment-variables', 'icon' => 'variables', 'badge' => $service->isDeployable ? null : 'missing-env'],
            ['label' => 'Persistent Storage', 'route' => 'project.service.storages', 'icon' => 'storages'],
            ['label' => 'Backups', 'route' => 'project.service.volume-backups.index', 'icon' => 'database', 'active' => str_starts_with($routeName, 'project.service.volume-backups')],
            ['label' => 'Runtime Logs', 'route' => 'project.service.logs', 'icon' => 'unordered-list'],
            ['label' => 'Terminal', 'route' => 'project.service.command', 'icon' => 'browser-terminal', 'visible' => $canAccessTerminal],
            ['label' => 'Files', 'route' => 'project.service.files', 'icon' => 'folder', 'visible' => $canAccessTerminal],
            ['label' => 'Analytics', 'route' => 'project.service.analytics', 'icon' => 'analytics'],
            ['label' => 'Scheduled Tasks', 'route' => 'project.service.scheduled-tasks.show', 'icon' => 'calendar', 'active' => str_starts_with($routeName, 'project.service.scheduled-tasks')],
            ['label' => 'Webhooks', 'route' => 'project.service.webhooks', 'icon' => 'webhook'],
            ['label' => 'Resource Operations', 'route' => 'project.service.resource-operations', 'icon' => 'server-update'],
            ['label' => 'Maintenance Mode', 'route' => 'project.service.maintenance', 'icon' => 'bandage'],
            ['label' => 'Security', 'route' => 'project.service.vulnerabilities', 'icon' => 'shield-alert', 'security' => $security],
            ['label' => 'Tags', 'route' => 'project.service.tags', 'icon' => 'tags'],
            ['label' => 'Danger Zone', 'route' => 'project.service.danger', 'icon' => 'danger'],
        ];
        $groups = [
            'Settings' => ['General', 'Template', 'Domains', 'Environment Variables', 'Persistent Storage'],
            'Observe & troubleshoot' => ['Runtime Logs', 'Terminal', 'Files', 'Analytics', 'Security'],
            'Automation' => ['Scheduled Tasks', 'Webhooks', 'Backups'],
            'Operations' => ['Resource Operations', 'Maintenance Mode', 'Tags'],
            'Danger Zone' => ['Danger Zone'],
        ];

        return [$items, $groups, []];
    }

    /**
     * settingsSearchItems() of bootstrap/helpers/shared.php for the command palette ("This page").
     *
     * @param  list<array{group: string, items: list<array<string, mixed>>}>  $menu
     * @return list<array{label: string, breadcrumb: string, search_text: string, href: string, navigate: bool}>
     */
    private static function searchItems(array $menu): array
    {
        $items = [];
        $add = function (string $label, string $breadcrumb, string $href, bool $navigate) use (&$items): void {
            $items[] = ['label' => $label, 'breadcrumb' => $breadcrumb, 'search_text' => $label.' '.$breadcrumb, 'href' => url($href), 'navigate' => $navigate];
        };
        foreach ($menu as $group) {
            foreach ($group['items'] as $item) {
                $add($item['label'], $group['group'], $item['href'], $item['navigate']);
                // settingsSearchItems() adds the in-page sections of the application and database General pages.
                foreach ($item['sections'] as $section) {
                    $add($section['label'], $group['group'].' · '.$item['label'], $item['href'].'#'.$section['id'], true);
                }
            }
        }

        return $items;
    }
}
