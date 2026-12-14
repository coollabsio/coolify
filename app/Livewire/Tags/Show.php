<?php

namespace App\Livewire\Tags;

use App\Actions\Node\DeployNodeStack;
use App\Actions\Node\DeployNodeWorkload;
use App\Enums\NodeOperationStatus;
use App\Http\Controllers\Api\DeployController;
use App\Livewire\Concerns\CreatesTags;
use App\Livewire\Concerns\RemembersCanvasView;
use App\Models\ApplicationDeploymentQueue;
use App\Models\NodeOperation;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Tag;
use App\Services\TagCanvas;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Title;
use Livewire\Component;
use Throwable;

#[Title('Tags | Coolify')]
class Show extends Component
{
    use AuthorizesRequests;
    use CreatesTags;
    use RemembersCanvasView;

    #[Locked]
    public ?string $tagName = null;

    #[Locked]
    public ?Collection $tags = null;

    #[Locked]
    public ?Tag $tag = null;

    #[Locked]
    public ?Collection $applications = null;

    #[Locked]
    public ?Collection $services = null;

    /** Cluster applications and databases (NodeWorkload), shown and counted only while Nodes are on. */
    #[Locked]
    public ?Collection $clusterApplications = null;

    #[Locked]
    public ?Collection $clusterStacks = null;

    #[Locked]
    public ?string $webhook = null;

    #[Locked]
    public ?array $deploymentsPerTagPerServer = null;

    /** Sort of the active deployments table, such as `resource-asc`; null keeps them grouped by server. */
    #[Locked]
    public ?string $deploymentSort = null;

    /** The "Connect to resources" modal on small screens, where the tags canvas is not shown. */
    public bool $connectResourcesOpen = false;

    public function mount()
    {
        if (str($this->tagName)->isEmpty() && $this->prefersCanvasView('tags')) {
            return $this->redirectRoute('tags.canvas', navigate: true);
        }

        try {
            $this->tags = Tag::ownedByCurrentTeam()
                ->withCount(nodesEnabled() ? ['applications', 'services', 'nodeWorkloads', 'nodeStacks'] : ['applications', 'services'])
                ->get()
                ->unique('name')
                ->sortBy('name')
                ->values();

            if (str($this->tagName)->isNotEmpty()) {
                $tag = $this->tags->where('name', $this->tagName)->first();
                if (! $tag) {
                    return redirect()->route('tags.show');
                }

                $this->webhook = generateTagDeployWebhook($tag->name);
                $this->applications = $tag->applications()->get();
                $this->services = $tag->services()->get();
                $this->tag = $tag;
                $this->loadClusterResources();
                $this->getDeployments();
            } else {
                $this->deploymentsPerTagPerServer = [];
            }
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    private function loadClusterResources(): void
    {
        $this->clusterApplications = nodesEnabled() ? $this->tag->nodeWorkloads()->get() : collect();
        $this->clusterStacks = nodesEnabled() ? $this->tag->nodeStacks()->get() : collect();
    }

    /**
     * Livewire restores the tags from the snapshot on every request after the page load, without a team check.
     * A page that is still open must stop working for a user who is no longer in the team of the tags.
     */
    public function hydrate(): void
    {
        foreach ($this->tags ?? [] as $tag) {
            $this->authorize('view', $tag);
        }
    }

    public function getDeployments()
    {
        try {
            if (! $this->applications) {
                $this->deploymentsPerTagPerServer = [];

                return;
            }

            $resource_ids = $this->applications->pluck('id');
            $this->deploymentsPerTagPerServer = ApplicationDeploymentQueue::whereIn('status', ['in_progress', 'queued'])->whereIn('application_id', $resource_ids)->get([
                'id',
                'application_id',
                'application_name',
                'deployment_url',
                'pull_request_id',
                'server_name',
                'server_id',
                'status',
            ])->toBase()->map(fn (ApplicationDeploymentQueue $deployment): array => $deployment->toArray())
                ->concat($this->clusterDeployments())
                ->sortBy('id')->groupBy('server_name')->toArray();
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    /**
     * The queued and running deployments of the tagged cluster applications, databases, and stack
     * services, in the shape of an ApplicationDeploymentQueue row.
     *
     * @return Collection<int, array{id: int, application_name: string, deployment_url: string, server_name: string, status: string}>
     */
    private function clusterDeployments(): Collection
    {
        $workloadIds = ($this->clusterApplications ?? collect())->pluck('id')
            ->concat(NodeWorkload::query()->whereIn('node_stack_id', ($this->clusterStacks ?? collect())->pluck('id'))->pluck('id'));
        if ($workloadIds->isEmpty()) {
            return collect();
        }

        return NodeOperation::query()
            ->with(['node', 'workload.environment.project', 'workload.stack'])
            ->whereIn('node_workload_id', $workloadIds->unique())
            ->whereIn('command_type', NodeOperation::DEPLOYMENT_COMMAND_TYPES)
            ->whereIn('status', [NodeOperationStatus::QUEUED, NodeOperationStatus::DISPATCHED, NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING])
            ->get()
            ->map(function (NodeOperation $operation): array {
                $workload = $operation->workload;
                $routeParameters = ['project_uuid' => $workload->environment->project->uuid, 'environment_uuid' => $workload->environment->uuid];

                return [
                    'id' => $operation->id,
                    'application_name' => $workload->stack === null ? $workload->name : "{$workload->stack->name} / {$workload->name}",
                    'deployment_url' => $workload->stack === null
                        ? route('project.cluster-application.deployment.show', [...$routeParameters, 'workload_uuid' => $workload->uuid, 'deployment_uuid' => $operation->uuid])
                        : route('project.cluster-stack.deployments', [...$routeParameters, 'stack_uuid' => $workload->stack->uuid]),
                    'server_name' => $operation->node?->name ?? '-',
                    'status' => in_array($operation->status, [NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING], true) ? 'in_progress' : 'queued',
                ];
            });
    }

    public function setDeploymentSort(string $sort): void
    {
        if (! in_array($sort, ['resource-asc', 'resource-desc', 'server-asc', 'server-desc', 'status-asc', 'status-desc'], true)) {
            return;
        }

        $this->deploymentSort = $sort;
    }

    /**
     * The active deployments as one list, in the order of the chosen table sort.
     *
     * @return Collection<int, array<string, mixed>>
     */
    private function activeDeployments(): Collection
    {
        $deployments = collect($this->deploymentsPerTagPerServer ?? [])->flatten(1);
        if ($this->deploymentSort === null) {
            return $deployments->values();
        }

        [$column, $direction] = explode('-', $this->deploymentSort, 2);
        $field = ['resource' => 'application_name', 'server' => 'server_name', 'status' => 'status'][$column];
        $order = $direction === 'desc' ? -1 : 1;

        return $deployments
            ->sort(fn (array $left, array $right): int => ($order * strcasecmp((string) $left[$field], (string) $right[$field]))
                ?: $left['id'] <=> $right['id'])
            ->values();
    }

    public function redeployAll()
    {
        try {
            $this->applications->each(function ($resource) {
                $this->authorize('deploy', $resource);
            });
            $this->services->each(function ($resource) {
                $this->authorize('deploy', $resource);
            });
            $message = collect([]);
            $this->applications->each(function ($resource) use ($message) {
                $deploy = new DeployController;
                $message->push($deploy->deploy_resource($resource));
            });
            $this->services->each(function ($resource) use ($message) {
                $deploy = new DeployController;
                $message->push($deploy->deploy_resource($resource));
            });
            $failures = $this->deployClusterResources();
            $this->dispatch('success', 'Mass deployment started.');
            if ($failures !== []) {
                $this->dispatch('error', 'Some cluster resources did not deploy: '.implode(' ', $failures));
            }
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Deploys the cluster applications, databases, and stacks of the tag. A tagged stack service
     * deploys its stack, once.
     *
     * @return list<string> one message for each resource that did not deploy
     */
    private function deployClusterResources(): array
    {
        $user = auth()->user();
        $stacks = $this->clusterStacks->keyBy('id');
        $workloads = collect();
        foreach ($this->clusterApplications as $workload) {
            if ($workload->node_stack_id === null) {
                $workloads->push($workload);
            } elseif (! $stacks->has($workload->node_stack_id) && $workload->stack !== null) {
                $stacks->put($workload->node_stack_id, $workload->stack);
            }
        }
        $workloads->each(fn (NodeWorkload $workload) => $this->authorize('deploy', $workload));
        $stacks->each(fn (NodeStack $stack) => $this->authorize('deploy', $stack));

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

    public function openConnectResources(): void
    {
        $this->connectResourcesOpen = true;
    }

    /**
     * Adds the tag to a resource of the tag's team, or removes it when the resource already has it.
     */
    public function toggleResource(string $uuid): void
    {
        try {
            $resource = app(TagCanvas::class)->resources($this->tag->team_id)->get($uuid);
            if (! $resource) {
                $this->dispatch('error', 'Resource not found.');

                return;
            }
            $this->authorize('update', $resource);

            if ($resource->tags->contains('id', $this->tag->id)) {
                $resource->tags()->detach($this->tag->id);
            } else {
                $resource->tags()->attach($this->tag->id);
            }

            $this->applications = $this->tag->applications()->get();
            $this->services = $this->tag->services()->get();
            $this->loadClusterResources();
            $this->getDeployments();
        } catch (\Exception $e) {
            handleError($e, $this);
        }
    }

    /**
     * Deletes the tag and removes it from every resource.
     */
    public function deleteTag()
    {
        try {
            $this->authorize('delete', $this->tag);
            // taggables rows cascade-delete via FK on tag_id
            $this->tag->delete();

            return $this->redirectRoute('tags.show', navigate: true);
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.tags.show', [
            'tagsJs' => ($this->tags ?? collect())->map(function (Tag $tag): array {
                // A cluster application counts as an application, a cluster stack as a service.
                $applicationsCount = (int) data_get($tag, 'applications_count', 0) + (int) data_get($tag, 'node_workloads_count', 0);
                $servicesCount = (int) data_get($tag, 'services_count', 0) + (int) data_get($tag, 'node_stacks_count', 0);

                return [
                    'id' => $tag->id,
                    'name' => $tag->name,
                    'href' => route('tags.show', ['tagName' => $tag->name]),
                    'applicationsCount' => $applicationsCount,
                    'servicesCount' => $servicesCount,
                    'resourceCount' => $applicationsCount + $servicesCount,
                ];
            })->values()->toArray(),
            'connectableResources' => $this->connectableResources(),
            'activeDeployments' => $this->activeDeployments(),
        ]);
    }

    /**
     * Resources of the tag's team for the "Connect to resources" modal, by "Project / Environment".
     * Loaded only while the modal is open.
     *
     * @return Collection<string, Collection<int, array{uuid: string, name: string, tagged: bool, can_update: bool}>>
     */
    private function connectableResources(): Collection
    {
        if (! $this->connectResourcesOpen || ! $this->tag) {
            return collect();
        }

        return app(TagCanvas::class)->resources($this->tag->team_id)
            ->groupBy(fn ($resource) => $resource->environment->project->name.' / '.$resource->environment->name)
            ->sortKeys(SORT_NATURAL | SORT_FLAG_CASE)
            ->map(fn (Collection $resources) => $resources->map(fn ($resource) => [
                'uuid' => $resource->uuid,
                'name' => $resource->name,
                'tagged' => $resource->tags->contains('id', $this->tag->id),
                'can_update' => auth()->user()->can('update', $resource),
            ])->values());
    }
}
