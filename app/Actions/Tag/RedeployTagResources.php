<?php

namespace App\Actions\Tag;

use App\Actions\Node\DeployNodeStack;
use App\Actions\Node\DeployNodeWorkload;
use App\Http\Controllers\Api\DeployController;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;
use Throwable;

/**
 * "Redeploy all" of a tag page (Livewire\Tags\Show::redeployAll() and Web\Tags\TagController::redeploy()): checks `deploy`
 * on every given application and service of the tag first, then deploys each one.
 */
class RedeployTagResources
{
    use AsAction;

    /**
     * @return list<string> one message for each cluster resource that did not deploy
     *
     * @throws AuthorizationException
     */
    public function handle(Collection $applications, Collection $services, Collection $clusterApplications = new Collection, Collection $clusterStacks = new Collection): array
    {
        $applications->each(fn ($resource) => Gate::authorize('deploy', $resource));
        $services->each(fn ($resource) => Gate::authorize('deploy', $resource));
        $applications->each(fn ($resource) => (new DeployController)->deploy_resource($resource));
        $services->each(fn ($resource) => (new DeployController)->deploy_resource($resource));

        return $this->deployClusterResources($clusterApplications, $clusterStacks);
    }

    /**
     * Deploys the cluster applications, databases, and stacks of the tag. A tagged stack service
     * deploys its stack, once.
     *
     * @param  Collection<int, NodeWorkload>  $clusterApplications
     * @param  Collection<int, NodeStack>  $clusterStacks
     * @return list<string> one message for each resource that did not deploy
     */
    private function deployClusterResources(Collection $clusterApplications, Collection $clusterStacks): array
    {
        $user = auth()->user();
        $stacks = $clusterStacks->keyBy('id');
        $workloads = collect();
        foreach ($clusterApplications as $workload) {
            if ($workload->node_stack_id === null) {
                $workloads->push($workload);
            } elseif (! $stacks->has($workload->node_stack_id) && $workload->stack !== null) {
                $stacks->put($workload->node_stack_id, $workload->stack);
            }
        }
        $workloads->each(fn (NodeWorkload $workload) => Gate::authorize('deploy', $workload));
        $stacks->each(fn (NodeStack $stack) => Gate::authorize('deploy', $stack));

        $failures = [];
        foreach ($workloads as $workload) {
            try {
                DeployNodeWorkload::run($workload, $user);
            } catch (Throwable $exception) {
                $failures[] = "{$workload->name}: {$exception->getMessage()}";
            }
        }
        foreach ($stacks as $stack) {
            try {
                DeployNodeStack::run($stack, $user);
            } catch (Throwable $exception) {
                $failures[] = "{$stack->name}: {$exception->getMessage()}";
            }
        }

        return $failures;
    }
}
