<?php

namespace App\Actions\Project;

use App\Models\Environment;
use App\Models\Project;
use App\Models\User;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The environment list of the project page. The Livewire page (Livewire\Project\Show) and its Svelte version
 * (Web\ProjectShowController::show()) use this action.
 */
class ListProjectEnvironments
{
    use AsAction;

    /**
     * The project of the team, with its environments in creation order and their resource counts.
     *
     * @throws ModelNotFoundException when the team has no project with this UUID
     */
    public function handle(string $projectUuid, int $teamId): Project
    {
        return Project::where('team_id', $teamId)
            ->where('uuid', $projectUuid)
            ->with([
                'environments' => fn ($query) => $query
                    ->withCount([
                        'applications',
                        'services',
                        'postgresqls',
                        'redis',
                        'keydbs',
                        'dragonflies',
                        'clickhouses',
                        'mongodbs',
                        'mysqls',
                        'mariadbs',
                        'sqlites',
                    ])
                    ->orderBy('created_at'),
            ])
            ->firstOrFail();
    }

    /**
     * The rows of the list, sorted by Environment::compareNames(). The links that the user may not use are null.
     *
     * @return list<array{uuid: string, name: string, description: string|null, resourceCount: int, href: string, settingsHref: string|null, addResourceHref: string|null}>
     */
    public static function rows(Project $project, User $user, bool $absolute = true): array
    {
        return $project->environments
            ->sort(fn (Environment $first, Environment $second): int => Environment::compareNames($first->name, $second->name))
            ->values()
            ->map(function (Environment $environment) use ($project, $user, $absolute): array {
                $parameters = ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid];

                return [
                    'uuid' => $environment->uuid,
                    'name' => $environment->name,
                    'description' => $environment->description,
                    'resourceCount' => (int) collect([
                        $environment->applications_count,
                        $environment->services_count,
                        $environment->postgresqls_count,
                        $environment->redis_count,
                        $environment->keydbs_count,
                        $environment->dragonflies_count,
                        $environment->clickhouses_count,
                        $environment->mongodbs_count,
                        $environment->mysqls_count,
                        $environment->mariadbs_count,
                        $environment->sqlites_count,
                    ])->sum(),
                    'href' => route('project.resource.index', $parameters, $absolute),
                    'settingsHref' => $user->can('update', $environment)
                        ? route('project.environment.edit', $parameters, $absolute)
                        : null,
                    'addResourceHref' => $user->can('createAnyResource', [$environment])
                        ? route('project.resource.create', $parameters, $absolute)
                        : null,
                ];
            })
            ->values()
            ->all();
    }
}
