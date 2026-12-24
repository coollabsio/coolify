<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Node\MoveClusterResource;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Environment;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Models\User;
use App\Support\ClusterResourceOperations;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Throwable;

/**
 * The Resource Operations page of a cluster application, database, or stack (Livewire
 * Project\Shared\ClusterResourceOperations): components/resource/sections/ClusterResourceOperations.svelte. Clone or move the
 * resource to another environment of its team. ClusterResourceLayout::abortUnlessPageExists() has the 404 of a preview and of a
 * service of a stack.
 */
class ClusterResourceOperationsSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.cluster-application.resource-operations', 'project.cluster-stack.resource-operations'];
    }

    public static function component(): string
    {
        return 'ClusterResourceOperations';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload|NodeStack $resource */
        if (! Gate::allows('update', $resource)) {
            return ['operations' => null];
        }
        $type = $resource instanceof NodeStack ? 'cluster-stack' : 'cluster-application';
        $parameters = $request->route()->parameters();

        return ['operations' => [
            'kind' => ClusterResourceOperations::kind($resource),
            'hasGitSource' => $resource instanceof NodeStack && $resource->hasGitSource(),
            'projectId' => (int) $resource->project_id,
            'environmentId' => (int) $resource->environment_id,
            'environmentReferences' => MoveClusterResource::environmentReferences($resource),
            'projects' => ClusterResourceOperations::projects($resource)->map(fn (Project $project): array => [
                'id' => (int) $project->id,
                'name' => (string) $project->name,
                'environments' => $project->environments->map(fn (Environment $environment): array => [
                    'id' => (int) $environment->id,
                    'name' => (string) $environment->name,
                ])->values()->all(),
            ])->all(),
            'urls' => [
                'clone' => route("project.{$type}.resource-operations.clone", $parameters, absolute: false),
                'move' => route("project.{$type}.resource-operations.move", $parameters, absolute: false),
            ],
        ]];
    }

    public static function routes(string $type): void
    {
        Route::post('/resource-operations/clone', [self::class, 'clone'])->name("project.{$type}.resource-operations.clone");
        Route::post('/resource-operations/move', [self::class, 'move'])->name("project.{$type}.resource-operations.move");
    }

    /** Livewire ClusterResourceOperations::cloneTo(). */
    public function clone(Request $request): JsonResponse
    {
        return $this->run($request, ClusterResourceOperations::clone(...));
    }

    /** Livewire ClusterResourceOperations::moveTo(). */
    public function move(Request $request): JsonResponse
    {
        return $this->run($request, ClusterResourceOperations::move(...));
    }

    /**
     * Answers the page to open as `redirect`. Like handleError(), a failure is an error toast.
     *
     * @param  callable(NodeWorkload|NodeStack, int, User): string  $operation
     */
    private function run(Request $request, callable $operation): JsonResponse
    {
        /** @var NodeWorkload|NodeStack $resource */
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        // The 404 of the Livewire mount().
        abort_if($resource instanceof NodeWorkload && ($resource->isPreview() || $resource->node_stack_id !== null), 404);
        $environmentId = (int) $request->validate(['environmentId' => ['required', 'integer']])['environmentId'];
        try {
            $url = $operation($resource, $environmentId, $request->user());
        } catch (ModelNotFoundException $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            return SectionResponse::error(e($exception->getMessage()));
        }

        return SectionResponse::toasts([], ['redirect' => $url]);
    }
}
