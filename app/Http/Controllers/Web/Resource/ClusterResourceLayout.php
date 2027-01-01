<?php

namespace App\Http\Controllers\Web\Resource;

use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\ScheduledTask;
use App\Support\ClusterLifecycle;
use App\Support\ClusterMoveOptions;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;

/**
 * The frame of the cluster application, cluster database, and cluster stack pages
 * (components/resource/ClusterResourceLayout.svelte): the Svelte version of
 * livewire/project/{cluster-application,cluster-stack}/show.blade.php around the section, and of the sidebars
 * components/{cluster-applications,cluster-stacks}/sidebar.blade.php. ResourceLayout::props() calls it for these types.
 * The state that changes without a page load is in ClusterResourceLive.
 */
final class ClusterResourceLayout
{
    /** The page titles of the show.blade.php files, by the route name after "project.cluster-….". */
    private const TITLES = [
        'show' => 'General',
        'domains' => 'Domains',
        'ports' => 'Published Ports',
        'environment-variables' => 'Environment Variables',
        'storage' => 'Persistent Storage',
        'storages' => 'Persistent Storage',
        'advanced' => 'Advanced',
        'healthcheck' => 'Healthcheck',
        'resource-limits' => 'Resource Limits',
        'deployments' => 'Deployment Logs',
        'deployment.show' => 'Deployment',
        'build.show' => 'Deployment',
        'logs' => 'Runtime Logs',
        'metrics' => 'Metrics',
        'git-source' => 'Git Source',
        'servers' => 'Scaling',
        'previews' => 'Previews',
        'webhooks' => 'Webhooks',
        'backups' => 'Backups',
        'backup.show' => 'Backups',
        'scheduled-tasks' => 'Scheduled Tasks',
        'terminal' => 'Terminal',
        'files' => 'Files',
        'tags' => 'Tags',
        'resource-operations' => 'Resource Operations',
        'maintenance' => 'Maintenance Mode',
        'danger' => 'Danger Zone',
    ];

    /**
     * @return array<string, mixed>
     */
    public static function props(ConfigurationResource $resolved, Request $request, string $routeName): array
    {
        /** @var NodeWorkload|NodeStack $resource */
        $resource = $resolved->resource;
        $workload = $resource instanceof NodeWorkload ? $resource : null;
        $stack = $workload === null ? $resource : ($workload->node_stack_id === null ? null : $workload->stack);
        $canUpdate = Gate::allows('update', $resource);
        $canDeploy = Gate::allows('deploy', $resource);
        $layoutParameters = ['type' => $resolved->type, 'uuid' => $resource->uuid];
        $menu = $workload === null
            ? self::stackMenu($resource, $resolved, $request, self::sectionOf($routeName))
            : self::workloadMenu($workload, $resolved, $request, self::sectionOf($routeName));

        return [
            'type' => $resolved->type,
            'uuid' => $resource->uuid,
            'name' => (string) $resource->name,
            'kind' => $workload?->kindLabel() ?? 'stack',
            'inStack' => $workload !== null && $stack !== null,
            'hasGitSource' => $workload === null && $resource->hasGitSource(),
            'menu' => $menu,
            // A service of a stack is one level below its stack: the menu of the stack stays one Back away.
            'stackMenu' => $workload !== null && $stack !== null ? self::stackMenu($stack, $resolved, $request, null) : null,
            // The stack page has no search items, like its Blade sidebar.
            'searchItems' => $workload === null ? null : self::searchItems($menu),
            'canDeploy' => $canDeploy,
            'canUpdate' => $canUpdate,
            'live' => ClusterResourceLive::props($resolved, $request),
            'move' => $workload !== null && $canDeploy && $canUpdate ? self::moveProps($workload, '', '') : null,
            'urls' => [
                'status' => route('resource.layout.status', $layoutParameters, absolute: false),
                'section' => route('resource.layout.section', $layoutParameters, absolute: false),
                'star' => route('resource.layout.star', $layoutParameters, absolute: false),
                'action' => route('resource.layout.action', [...$layoutParameters, 'action' => '__action__'], absolute: false),
            ],
        ];
    }

    /**
     * The "Move to another server" dialog for the selected servers, or null when the application cannot move.
     *
     * @return array<string, mixed>|null
     */
    public static function moveProps(NodeWorkload $workload, string $source, string $target): ?array
    {
        $workload->loadMissing('nodes.cluster');
        $options = ClusterMoveOptions::for($workload, $source, $target);
        if ($options['moveSourceOptions'] === [] || $options['moveTargetOptions'] === []) {
            return null;
        }

        return [
            'sources' => $options['moveSourceOptions'],
            'targets' => $options['moveTargetOptions'],
            'recovery' => $options['moveRecovery'],
            'group' => $options['moveGroup'],
            'image' => $options['moveImage'],
        ];
    }

    public static function title(ConfigurationResource $resolved, string $routeName): string
    {
        return str((string) $resolved->resource->name)->limit(10).' > '.(self::TITLES[self::sectionOf($routeName)] ?? 'General').' | Coolify';
    }

    /**
     * registerMainNavContext() of the sidebars.
     *
     * @return list<array{depth: int, label: string, backTitle: string, name: string}>
     */
    public static function navContext(ConfigurationResource $resolved): array
    {
        $resource = $resolved->resource;
        $stack = self::breadcrumbResource($resolved);
        $levels = [['depth' => 0, 'label' => 'Dashboard', 'backTitle' => 'Back to the main menu', 'name' => (string) $stack->name]];
        if (! $stack->is($resource)) {
            $levels[] = ['depth' => 1, 'label' => 'Stack', 'backTitle' => 'Back to the stack menu', 'name' => (string) $resource->name];
        }

        return $levels;
    }

    /**
     * The resource of the top breadcrumb: a stack is the resource of its pages and of the pages of its services.
     */
    public static function breadcrumbResource(ConfigurationResource $resolved): NodeWorkload|NodeStack
    {
        $resource = $resolved->resource;

        return $resource instanceof NodeWorkload && $resource->node_stack_id !== null ? $resource->stack : $resource;
    }

    /**
     * The 404 rules of mount() of Livewire Project\{ClusterApplication,ClusterStack}\Show: a page that the resource does
     * not have, and a deployment, build, or scheduled task of another resource.
     */
    public static function abortUnlessPageExists(ConfigurationResource $resolved, Request $request, string $routeName): void
    {
        $resource = $resolved->resource;
        $section = self::sectionOf($routeName);
        if ($resource instanceof NodeStack) {
            $taskUuid = $request->query('task_uuid');
            abort_if($section === 'scheduled-tasks' && is_string($taskUuid) && $taskUuid !== '' && ! ScheduledTask::query()
                ->where('uuid', $taskUuid)
                ->whereIn('node_workload_id', $resource->workloads()->select('id'))
                ->exists(), 404);

            return;
        }

        abort_unless(match ($section) {
            'deployment.show' => ClusterLifecycle::deployments($resource)->where('uuid', $request->route('deployment_uuid'))->exists(),
            'build.show' => $resource->builds()->where('uuid', $request->route('build_uuid'))->exists(),
            // A database has no public domain (decision 0010) and runs one replica.
            'domains', 'servers' => ! $resource->isDatabase(),
            // Only a Git application has previews and the Advanced page, and a preview is not a webhook target (decision 0025).
            'previews', 'advanced' => $resource->canHavePreviews(),
            'webhooks' => ! $resource->isPreview(),
            // A preview or a service of a stack is cloned and moved with its application or stack.
            'resource-operations' => ! $resource->isPreview() && $resource->node_stack_id === null,
            'git-source' => $resource->buildsFromGit(),
            // Maintenance mode is for an application, not a database, preview, or service of a stack (decision 0052).
            'maintenance' => $resource->supportsMaintenanceMode(),
            default => true,
        }, 404);
    }

    private static function sectionOf(string $routeName): string
    {
        return str($routeName)->after('project.')->after('.')->value();
    }

    /**
     * components/cluster-applications/sidebar.blade.php. An item without a section is a v4 page that clusters do not
     * have yet: it stays in the menu, disabled, so both menus keep the same shape.
     *
     * @return array<string, mixed>
     */
    private static function workloadMenu(NodeWorkload $workload, ConfigurationResource $resolved, Request $request, string $section): array
    {
        $terminal = $request->user()?->can('canAccessTerminal') ?? false;
        // A preview or a service of a stack is cloned and moved with its application or stack.
        $operations = ! $workload->isPreview() && $workload->node_stack_id === null ? 'resource-operations' : null;
        $observe = [
            ['logs', 'Runtime Logs', 'unordered-list'],
            // Not in the v4 database menu: on a cluster, a database deploys like an application.
            ['deployments', 'Deployment Logs', 'time-back'],
            ['terminal', 'Terminal', 'browser-terminal', $terminal],
            ['files', 'Files', 'folder', $terminal],
            ['metrics', 'Metrics', 'graph'],
        ];

        $groups = $workload->isDatabase()
            ? [
                'Settings' => [
                    ['show', 'General', 'settings'],
                    ['ports', 'Published Ports', 'network'],
                    ['environment-variables', 'Environment Variables', 'variables'],
                    ['storage', 'Persistent Storage', 'storages'],
                    ['healthcheck', 'Healthcheck', 'feedback'],
                ],
                'Observe & troubleshoot' => [...$observe, [null, 'Security', 'shield-alert']],
                'Automation' => [
                    ['scheduled-tasks', 'Scheduled Tasks', 'calendar'],
                    ['webhooks', 'Webhooks', 'webhook'],
                    ['backups', 'Backups', 'database'],
                ],
                'Operations' => [
                    [$operations, 'Resource Operations', 'server-update'],
                    ['resource-limits', 'Resource Limits', 'cpu'],
                    ['tags', 'Tags', 'tags'],
                ],
                'Danger Zone' => [['danger', 'Danger Zone', 'danger']],
            ]
            : [
                'Settings' => [
                    ['show', 'General', 'settings'],
                    ['servers', 'Scaling', 'layers'],
                    ['domains', 'Domains', 'globe'],
                    ['ports', 'Published Ports', 'network'],
                    ['environment-variables', 'Environment Variables', 'variables'],
                    ['storage', 'Persistent Storage', 'storages'],
                    // Only a Git application has settings of the v4 Advanced page on a cluster.
                    [$workload->canHavePreviews() ? 'advanced' : null, 'Advanced', 'grid'],
                    ['healthcheck', 'Healthcheck', 'feedback'],
                ],
                'Observe & troubleshoot' => [...$observe, [null, 'Analytics', 'analytics'], [null, 'Security', 'shield-alert']],
                'Deploy' => [
                    ['git-source', 'Git Source', 'sources', $workload->buildsFromGit()],
                    ['previews', 'Previews', 'eye', $workload->canHavePreviews()],
                ],
                'Automation' => [
                    ['scheduled-tasks', 'Scheduled Tasks', 'calendar'],
                    // A preview is not a webhook target (decision 0025).
                    ['webhooks', 'Webhooks', 'webhook', ! $workload->isPreview()],
                    ['backups', 'Backups', 'database'],
                ],
                'Operations' => [
                    [$operations, 'Resource Operations', 'server-update'],
                    // Maintenance mode (decision 0052): an application only, not a preview or a service of a stack.
                    [$workload->supportsMaintenanceMode() ? 'maintenance' : null, 'Maintenance Mode', 'bandage'],
                    ['resource-limits', 'Resource Limits', 'cpu'],
                    // No Rollback page: a rollback is on a deployment in Deployment Logs (decision 0017).
                    ['tags', 'Tags', 'tags'],
                ],
                'Danger Zone' => [['danger', 'Danger Zone', 'danger']],
            ];

        // In-page sections (cards) for the command palette. The sidebar shows them under the active page, except for
        // General, whose sections stay off the sidebar.
        $pageSections = [
            'show' => $workload->isDatabase()
                ? [
                    ['id' => 'database-details-section', 'label' => 'Database details'],
                    ['id' => 'access-section', 'label' => 'Access'],
                ]
                : [
                    ['id' => 'cluster-application-details', 'label' => 'Application details'],
                    ['id' => 'cluster-application-access', 'label' => 'Access'],
                    ['id' => 'cluster-application-build', 'label' => 'Build & deploy'],
                    ['id' => 'cluster-application-container', 'label' => 'Container'],
                ],
            'advanced' => [
                ['id' => 'advanced-build-section', 'label' => 'Build & deploy'],
            ],
            'resource-limits' => [
                ['id' => 'cluster-application-cpu-limits', 'label' => 'CPU'],
                ['id' => 'cluster-application-memory-limits', 'label' => 'Memory'],
            ],
        ];

        return [
            'label' => $workload->isDatabase() ? 'Cluster database sections' : 'Cluster application sections',
            // Pages that the user can star (components/starred-menu).
            'starredMenu' => $workload->isDatabase() ? 'cluster-database' : 'cluster-application',
            'backToStack' => $workload->node_stack_id === null ? null : route('project.cluster-stack.show', self::stackParameters($resolved, $workload->stack), absolute: false),
            'groups' => self::groups($groups, 'project.cluster-application.', $resolved->routeParameters(), match ($section) {
                'deployment.show', 'build.show' => 'deployments',
                'backup.show' => 'backups',
                default => $section,
            }, $pageSections, experimental: ['files']),
        ];
    }

    /**
     * components/cluster-stacks/sidebar.blade.php. $section is null for the copy on the pages of a service.
     *
     * @return array<string, mixed>
     */
    private static function stackMenu(NodeStack $stack, ConfigurationResource $resolved, Request $request, ?string $section): array
    {
        $terminal = $request->user()?->can('canAccessTerminal') ?? false;

        return [
            'label' => 'Cluster stack sections',
            'starredMenu' => 'cluster-stack',
            'backToStack' => null,
            'groups' => self::groups([
                'Settings' => [
                    ['show', 'General', 'settings'],
                    ['domains', 'Domains', 'globe'],
                    ['environment-variables', 'Environment Variables', 'variables'],
                    ['storages', 'Persistent Storage', 'storages'],
                ],
                'Observe & troubleshoot' => [
                    ['logs', 'Runtime Logs', 'unordered-list'],
                    // Not in the v4 service menu: the deploys of the stack (node_stack_deployments).
                    ['deployments', 'Deployment Logs', 'time-back'],
                    ['terminal', 'Terminal', 'browser-terminal', $terminal],
                    [null, 'Files', 'folder', $terminal],
                    [null, 'Analytics', 'analytics'],
                    [null, 'Security', 'shield-alert'],
                ],
                'Automation' => [
                    ['scheduled-tasks', 'Scheduled Tasks', 'calendar'],
                    ['webhooks', 'Webhooks', 'webhook'],
                    ['backups', 'Backups', 'database'],
                ],
                'Operations' => [
                    ['resource-operations', 'Resource Operations', 'server-update'],
                    [null, 'Maintenance Mode', 'bandage'],
                    ['tags', 'Tags', 'tags'],
                ],
                'Danger Zone' => [['danger', 'Danger Zone', 'danger', Gate::allows('delete', $stack)]],
            ], 'project.cluster-stack.', self::stackParameters($resolved, $stack), $section, experimental: ['Files']),
        ];
    }

    /**
     * @param  array<string, list<array{0: ?string, 1: string, 2: string, 3?: bool}>>  $groups  [section or null (disabled), label, icon, visible]
     * @param  array<string, string>  $parameters
     * @param  array<string, list<array{id: string, label: string}>>  $pageSections
     * @param  list<string>  $experimental  The sections, or the labels of disabled items, with the experimental icon.
     * @return list<array{group: string, items: list<array<string, mixed>>}>
     */
    private static function groups(array $groups, string $prefix, array $parameters, ?string $active, array $pageSections = [], array $experimental = []): array
    {
        return collect($groups)
            ->map(fn (array $items, string $group): array => [
                'group' => $group,
                'items' => collect($items)
                    ->filter(fn (array $item): bool => $item[3] ?? true)
                    ->map(fn (array $item): array => [
                        // The route name: the key of the starred pages.
                        'key' => $item[0] === null ? null : $prefix.$item[0],
                        'label' => $item[1],
                        'icon' => $item[2],
                        // null: "Not available on clusters yet".
                        'href' => $item[0] === null ? null : route($prefix.$item[0], $parameters, absolute: false),
                        'active' => $item[0] !== null && $item[0] === $active,
                        'experimental' => in_array($item[0] ?? $item[1], $experimental, true),
                        'sections' => $pageSections[$item[0] ?? ''] ?? [],
                        'showSections' => $item[0] !== 'show',
                    ])
                    ->values()
                    ->all(),
            ])
            ->filter(fn (array $group): bool => $group['items'] !== [])
            ->values()
            ->all();
    }

    /**
     * settingsSearchItems() of bootstrap/helpers/shared.php for the command palette ("This page").
     *
     * @param  array<string, mixed>  $menu
     * @return list<array{label: string, breadcrumb: string, search_text: string, href: string, navigate: bool}>
     */
    private static function searchItems(array $menu): array
    {
        $items = [];
        $add = function (string $label, string $breadcrumb, string $href) use (&$items): void {
            $items[] = ['label' => $label, 'breadcrumb' => $breadcrumb, 'search_text' => $label.' '.$breadcrumb, 'href' => url($href), 'navigate' => true];
        };
        foreach ($menu['groups'] as $group) {
            foreach ($group['items'] as $item) {
                if ($item['href'] === null) {
                    continue;
                }
                $add($item['label'], $group['group'], $item['href']);
                foreach ($item['sections'] as $section) {
                    $add($section['label'], $group['group'].' · '.$item['label'], $item['href'].'#'.$section['id']);
                }
            }
        }

        return $items;
    }

    /**
     * @return array{project_uuid: string, environment_uuid: string, stack_uuid: string}
     */
    private static function stackParameters(ConfigurationResource $resolved, NodeStack $stack): array
    {
        return ['project_uuid' => $resolved->project->uuid, 'environment_uuid' => $resolved->environment->uuid, 'stack_uuid' => $stack->uuid];
    }
}
