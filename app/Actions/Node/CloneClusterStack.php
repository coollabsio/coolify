<?php

namespace App\Actions\Node;

use App\Enums\NodeGitSourceKind;
use App\Models\Environment;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Services\NodeStack\NodeStackGitSource;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * Clones a cluster stack into an environment of its team, like the v4 Clone resource for a
 * service. CreateClusterStack creates the clone from the Compose file and the Git source of the
 * source stack, so the clone gets its own services, generated values, domains, and empty volumes
 * (decision 0007). The variables that a user added to a service and the scheduled tasks are
 * copied. The clone runs on the same cluster and starts stopped.
 */
class CloneClusterStack
{
    use AsAction;

    public function handle(NodeStack $source, Environment $environment, User $requestedBy): NodeStack
    {
        $project = $environment->project;
        if ($project === null || (int) $project->team_id !== (int) $source->team_id) {
            throw new RuntimeException('The environment does not belong to the team of this resource.');
        }
        $cluster = $source->cluster ?? throw new RuntimeException('This stack does not run on a cluster.');
        $services = app(AccessResolver::class)->withoutVisibilityScope(fn () => $source->workloads()->with('nodes')->get());
        $git = $source->hasGitSource() ? new NodeStackGitSource(
            $source->git_repository,
            (string) $source->git_branch,
            (string) $source->base_directory,
            (string) $source->compose_location,
            (string) $source->commit_sha,
            NodeGitSourceKind::sourceOf($source),
        ) : null;

        $clone = CreateClusterStack::run(
            $project,
            $environment,
            $cluster,
            (string) $source->compose_raw,
            $requestedBy,
            name: Str::limit('clone-of-'.$source->name, 200, ''),
            template: $source->template,
            git: $git,
            spread: $services->flatMap(fn (NodeWorkload $service) => $service->nodes->pluck('id'))->unique()->count() > 1,
        );
        $clone->update($source->only(['is_git_submodules_enabled', 'is_git_lfs_enabled', 'is_git_shallow_clone_enabled', 'is_failover_enabled']));
        $clone->tags()->attach($source->tags()->pluck('tags.id'));

        $cloneServices = app(AccessResolver::class)->withoutVisibilityScope(fn () => $clone->workloads()->get()->keyBy('stack_service'));
        foreach ($services as $service) {
            $cloneService = $cloneServices->get($service->stack_service);
            if ($cloneService === null) {
                continue;
            }
            // The variables of the Compose file keep the generated values of the clone.
            CloneClusterWorkload::copyVariables($service, $cloneService, onlyMissing: true);
            CloneClusterWorkload::copyScheduledTasks($service, $cloneService);
        }

        return $clone;
    }
}
