<?php

namespace App\Support;

use App\Models\Environment;
use App\Models\Project;
use App\Models\Tag;
use Illuminate\Support\Collection;

/**
 * The `breadcrumbs` prop (shape of ShellBreadcrumbs::forRequest()) of the Svelte canvas and tag pages: the project,
 * environment, and tag switchers of components/top-breadcrumb.blade.php.
 */
final class CanvasBreadcrumbs
{
    /**
     * The project switcher, and the environment switcher when an environment is given. Like the Blade breadcrumb, the
     * project links go to `$projectRoute` (project.show, or shared-variables.project.show on the shared variables pages).
     *
     * @return array{context: null, switchers: list<array<string, mixed>>}
     */
    public static function forProject(Project $project, ?Environment $environment = null, string $projectRoute = 'project.show'): array
    {
        $projects = currentTeam()?->projects()->get() ?? collect();
        $switchers = [[
            'title' => 'Projects',
            'label' => $project->name,
            'uuid' => $project->uuid,
            'items' => $projects->map(fn (Project $item): array => [
                'label' => $item->name,
                'uuid' => $item->uuid,
                'href' => route($projectRoute, ['project_uuid' => $item->uuid], absolute: false),
                'active' => $item->uuid === $project->uuid,
            ])->values()->all(),
            'status' => null,
            'variant' => 'plain',
        ]];

        if ($environment) {
            $switchers[] = [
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
        }

        return ['context' => null, 'switchers' => $switchers];
    }

    /**
     * The "Tags" context and the tag switcher of a tag page ("All tags", then every tag of the team).
     *
     * @param  Collection<int, Tag>  $tags
     * @return array{context: array{label: string, href: string}, switchers: list<array<string, mixed>>}
     */
    public static function forTag(Tag $tag, Collection $tags): array
    {
        return [
            'context' => ['label' => 'Tags', 'href' => route('tags.show')],
            'switchers' => [[
                'title' => 'Tags',
                'label' => $tag->name,
                'uuid' => null,
                'items' => [
                    ['label' => 'All tags', 'uuid' => null, 'href' => route('tags.show', absolute: false), 'active' => false],
                    ...$tags->map(fn (Tag $item): array => [
                        'label' => $item->name,
                        'uuid' => null,
                        'href' => route('tags.show', ['tagName' => $item->name], absolute: false),
                        'active' => $item->name === $tag->name,
                    ])->values()->all(),
                ],
                'status' => null,
            ]],
        ];
    }
}
