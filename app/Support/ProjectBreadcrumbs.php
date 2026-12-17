<?php

namespace App\Support;

use App\Models\Environment;
use App\Models\Project;

/**
 * The `breadcrumbs` prop (shape of ShellBreadcrumbs::forRequest()) of the Svelte project page: the project
 * switcher of components/top-breadcrumb.blade.php, with the projects of the current team.
 */
final class ProjectBreadcrumbs
{
    /**
     * @return array{context: null, switchers: list<array{title: string, label: string, uuid: string, items: list<array{label: string, uuid: string, href: string, active: bool}>, status: null, variant: 'plain'}>}
     */
    public static function forProject(Project $project): array
    {
        $projects = currentTeam()?->projects()->get() ?? collect();

        return [
            'context' => null,
            'switchers' => [[
                'title' => 'Projects',
                'label' => $project->name,
                'uuid' => $project->uuid,
                'items' => $projects->map(fn (Project $item): array => [
                    'label' => $item->name,
                    'uuid' => $item->uuid,
                    'href' => route('project.show', ['project_uuid' => $item->uuid], absolute: false),
                    'active' => $item->uuid === $project->uuid,
                ])->values()->all(),
                'status' => null,
                'variant' => 'plain',
            ]],
        ];
    }

    /**
     * The project switcher, then the environment switcher of components/top-breadcrumb.blade.php (pages with an
     * environment in the route), with the environments of the project.
     *
     * @return array{context: null, switchers: list<array{title: string, label: string, uuid: string, items: list<array{label: string, uuid: string, href: string, active: bool}>, status: null, variant: 'plain'}>}
     */
    public static function forEnvironment(Project $project, Environment $environment): array
    {
        $breadcrumbs = self::forProject($project);
        $breadcrumbs['switchers'][] = [
            'title' => 'Environments',
            'label' => $environment->name,
            'uuid' => $environment->uuid,
            'items' => $project->environments()->get()->map(fn (Environment $item): array => [
                'label' => $item->name,
                'uuid' => $item->uuid,
                'href' => route('project.resource.index', ['project_uuid' => $project->uuid, 'environment_uuid' => $item->uuid], absolute: false),
                'active' => $item->uuid === $environment->uuid,
            ])->values()->all(),
            'status' => null,
            'variant' => 'plain',
        ];

        return $breadcrumbs;
    }
}
