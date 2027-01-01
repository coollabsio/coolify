<?php

namespace App\Actions\Node;

use App\Models\Environment;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Services\Access\AccessResolver;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * Moves a cluster application, database, or stack to another environment of its team, like the
 * v4 Move resource. A stack moves with its services, and an application with its previews. The
 * containers keep running: their `coolify.project` and `coolify.environment` labels change on the
 * next deploy. Internal DNS names are unique in the cluster, so they do not change.
 */
class MoveClusterResource
{
    use AsAction;

    public function handle(NodeWorkload|NodeStack $resource, Environment $environment): void
    {
        if ($resource instanceof NodeWorkload && ($resource->isPreview() || $resource->node_stack_id !== null)) {
            throw new RuntimeException('A preview or a service of a stack moves with its application or stack.');
        }
        $project = $environment->project;
        if ($project === null || (int) $project->team_id !== (int) $resource->team_id) {
            throw new RuntimeException('The environment does not belong to the team of this resource.');
        }
        $target = ['project_id' => $project->id, 'environment_id' => $environment->id];

        // The services and previews follow their stack or parent, also those that the access grants of the user hide.
        app(AccessResolver::class)->withoutVisibilityScope(fn () => DB::transaction(function () use ($resource, $target): void {
            $resource->update($target);
            NodeWorkload::query()
                ->where($resource instanceof NodeStack ? 'node_stack_id' : 'preview_of_id', $resource->id)
                ->get()
                ->each(fn (NodeWorkload $workload) => $workload->update($target));
        }));
    }

    /**
     * The variables that reference a shared variable of the project or the environment. After a
     * move they read the shared variables of the new project and environment.
     *
     * @return list<string>
     */
    public static function environmentReferences(NodeWorkload|NodeStack $resource): array
    {
        $workloads = $resource instanceof NodeStack
            ? app(AccessResolver::class)->withoutVisibilityScope(fn () => $resource->workloads()->get())
            : collect([$resource]);

        return $workloads
            ->flatMap(fn (NodeWorkload $workload) => $workload->environment_variables()->get()->concat($workload->environment_variables_preview()->get()))
            ->filter(fn ($variable): bool => preg_match('/{{\s*(project|environment)\./', (string) $variable->value) === 1)
            ->pluck('key')
            ->unique()
            ->values()
            ->all();
    }
}
