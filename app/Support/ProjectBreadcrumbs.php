<?php

namespace App\Support;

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
}
