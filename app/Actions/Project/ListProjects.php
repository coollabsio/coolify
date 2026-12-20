<?php

namespace App\Actions\Project;

use App\Models\Project;
use App\Models\User;
use Illuminate\Database\Eloquent\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The projects of the current team, as the project list shows them. The Livewire page (Livewire\Project\Index)
 * and its Svelte version (Web\ProjectController::index()) use this action.
 */
class ListProjects
{
    use AsAction;

    private const array RESOURCE_COUNTS = [
        'applications',
        'services',
        'postgresqls',
        'redis',
        'keydbs',
        'dragonflies',
        'clickhouses',
        'influxdbs',
        'mongodbs',
        'mysqls',
        'mariadbs',
        'sqlites',
    ];

    /**
     * @return Collection<int, Project>
     */
    public function handle(): Collection
    {
        // Only load what the page renders.
        return Project::ownedByCurrentTeam()
            ->with(['environments:id,uuid,name,project_id'])
            ->withCount(self::RESOURCE_COUNTS)
            ->get();
    }

    /**
     * @return array{uuid: string, name: string, description: string|null, iconUrl: string|null, href: string, environmentCount: int, resourceCount: int, createdAt: string, settingsHref: string|null, addResourceHref: string|null}
     */
    public static function item(Project $project, User $user, bool $absolute = true): array
    {
        $firstEnvironment = $project->environments->first();

        return [
            'uuid' => $project->uuid,
            'name' => $project->name,
            'description' => $project->description,
            'iconUrl' => $project->icon_path ? project_icon_url($project) : null,
            'href' => $project->navigateTo($absolute),
            'environmentCount' => $project->environments->count(),
            'resourceCount' => collect(self::RESOURCE_COUNTS)->sum(fn (string $relation): int => (int) $project->{$relation.'_count'}),
            'createdAt' => $project->created_at?->format('M j, Y') ?? '-',
            'settingsHref' => $user->can('update', $project)
                ? route('project.edit', ['project_uuid' => $project->uuid], $absolute)
                : null,
            'addResourceHref' => $firstEnvironment && $user->can('createAnyResource', [$firstEnvironment])
                ? route('project.resource.create', [
                    'project_uuid' => $project->uuid,
                    'environment_uuid' => $firstEnvironment->uuid,
                ], $absolute)
                : null,
        ];
    }
}
