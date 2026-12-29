<?php

namespace App\Actions\Project;

use App\Models\Environment;
use App\Models\Project;
use App\Models\User;
use App\Services\ProjectConfig\ConfigSyncStatus;
use App\Services\ProjectConfig\EnvironmentConfigurationPage;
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
                        'influxdbs',
                        'mongodbs',
                        'mysqls',
                        'mariadbs',
                        'sqlites',
                        // A service of a stack counts through its stack, like the environment resource list.
                        'nodeWorkloads' => fn ($query) => $query->whereNull('node_workloads.node_stack_id'),
                        'nodeStacks',
                    ])
                    ->orderBy('created_at'),
                'environments.configLink',
            ])
            ->firstOrFail();
    }

    /**
     * The rows of the list, sorted by Environment::compareNames(). The links that the user may not use are null.
     *
     * @return list<array{uuid: string, name: string, description: string|null, resourceCount: int, config: array{label: string, title: string, dotClass: string, href: string}|null, href: string, settingsHref: string|null, addResourceHref: string|null}>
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
                        $environment->influxdbs_count,
                        $environment->mongodbs_count,
                        $environment->mysqls_count,
                        $environment->mariadbs_count,
                        $environment->sqlites_count,
                        $environment->node_workloads_count,
                        $environment->node_stacks_count,
                    ])->sum(),
                    'config' => self::configSyncSummary($project, $environment, $absolute),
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

    /**
     * The coolify.json sync badge of an environment, or null without a config link or without access to its page.
     *
     * @return array{label: string, title: string, dotClass: string, href: string}|null
     */
    public static function configSyncSummary(Project $project, Environment $environment, bool $absolute = true): ?array
    {
        $status = ConfigSyncStatus::forEnvironment($environment);
        $url = EnvironmentConfigurationPage::url($environment->setRelation('project', $project), $absolute);
        if ($status === null || $url === null) {
            return null;
        }

        return [
            'label' => match ($status['state']) {
                'synced' => 'Synced',
                'applying' => 'Applying',
                'waiting' => 'Needs approval',
                'failed' => 'Sync failed',
                'paused' => 'Sync paused',
                default => 'Not synced yet',
            },
            'title' => "coolify.json: {$status['label']}",
            'href' => $url,
            'dotClass' => match ($status['tone']) {
                'success' => 'bg-emerald-500',
                'warning' => 'bg-warning',
                'error' => 'bg-red-500',
                'progress' => 'bg-coollabs dark:bg-brand-light animate-pulse',
                default => 'bg-neutral-400 dark:bg-neutral-500',
            },
        ];
    }
}
