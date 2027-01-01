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
     * @return array{started: bool, refused: list<string>} refused has one escaped message for each resource that did not deploy
     *
     * @throws AuthorizationException
     */
    public function handle(Collection $applications, Collection $services, Collection $clusterApplications = new Collection, Collection $clusterStacks = new Collection): array
    {
        $applications->each(fn ($resource) => Gate::authorize('deploy', $resource));
        $services->each(fn ($resource) => Gate::authorize('deploy', $resource));

        $deploy = new DeployController;
        $refused = [];
        foreach ($applications as $application) {
            $result = $deploy->deploy_resource($application);
            if ($result['deployment_uuid'] === null) {
                $refused[] = e("{$application->name}: {$result['message']}");
            }
        }
        $services->each(fn ($service) => $deploy->deploy_resource($service));

        $cluster = $this->deployClusterResources($clusterApplications, $clusterStacks);

        return [
            'started' => $services->isNotEmpty() || $applications->count() > count($refused) || $cluster['started'],
            'refused' => [...$refused, ...$cluster['refused']],
        ];
    }

    /**
     * Deploys the cluster applications, databases, and stacks of the tag. A tagged stack service
     * deploys its stack, once.
     *
     * @param  Collection<int, NodeWorkload>  $clusterApplications
     * @param  Collection<int, NodeStack>  $clusterStacks
     * @return array{started: bool, refused: list<string>}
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

        $refused = [];
        foreach ($workloads as $workload) {
            try {
                DeployNodeWorkload::run($workload, $user);
            } catch (Throwable $exception) {
                $refused[] = e("{$workload->name}: {$exception->getMessage()}");
            }
        }
        foreach ($stacks as $stack) {
            try {
                DeployNodeStack::run($stack, $user);
            } catch (Throwable $exception) {
                $refused[] = e("{$stack->name}: {$exception->getMessage()}");
            }
        }

        return ['started' => $workloads->count() + $stacks->count() > count($refused), 'refused' => $refused];
    }
}
