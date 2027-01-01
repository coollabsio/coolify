<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Shared\DeleteResource;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Jobs\DeleteNodeStackJob;
use App\Jobs\DeleteNodeWorkloadJob;
use App\Models\Node;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;

/**
 * The Danger zone page of a cluster application or cluster database (Livewire Project\Shared\Danger with a NodeWorkload)
 * and of a cluster stack (cluster-stack/partials/danger.blade.php): components/resource/sections/ClusterDanger.svelte.
 */
class ClusterDangerSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.cluster-application.danger', 'project.cluster-stack.danger'];
    }

    public static function component(): string
    {
        return 'ClusterDanger';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload|NodeStack $resource */
        $isStack = $resource instanceof NodeStack;
        $type = $isStack ? 'cluster-stack' : 'cluster-application';
        $parameters = $request->route()->parameters();

        return [
            'label' => $isStack ? 'stack' : $resource->kindLabel(),
            'name' => $resource->name ?? 'Application',
            'canDelete' => Gate::allows('delete', $resource),
            // Checked = the initial value of the Livewire property $delete_volumes.
            'checkboxes' => self::hasVolumes($resource)
                ? [['id' => 'delete_volumes', 'checked' => true, 'label' => $isStack
                    ? 'Permanently delete the persistent volumes of the services and the shared volumes of this stack, with their retained copies on every server.'
                    : 'Permanently delete the persistent volumes of this '.$resource->kindLabel().' and their retained copies on every server.']]
                : [],
            'unreachableServers' => $isStack ? [] : $resource->nodes()
                ->orderBy('name')
                ->get()
                ->reject(fn (Node $node): bool => $node->hasRecentFluxHeartbeat())
                ->pluck('name')
                ->all(),
            'urls' => [
                'delete' => route("project.{$type}.danger.delete", $parameters, absolute: false),
                'deleteFromCoolifyOnly' => $isStack ? null : route("project.{$type}.danger.delete-from-coolify-only", $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/danger/delete', [self::class, 'delete'])->name("project.{$type}.danger.delete");
        if ($type === 'cluster-application') {
            Route::post('/danger/delete-from-coolify-only', [self::class, 'deleteFromCoolifyOnly'])->name("project.{$type}.danger.delete-from-coolify-only");
        }
    }

    /**
     * Livewire Danger::delete() and ClusterStack\Show::delete(). Removing the containers waits for Sentinel on every
     * server, so it runs on the queue.
     */
    public function delete(Request $request): JsonResponse
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $resource = $resolved->resource;
        $this->authorize('delete', $resource);
        $input = $request->validate([
            'selectedActions' => ['present', 'array'],
            'selectedActions.*' => ['string'],
        ]);
        ensurePasswordConfirmation($request->input('password'));
        // Without volumes the dialog has no checkbox, and the Livewire property keeps its default.
        $deleteVolumes = ! self::hasVolumes($resource) || in_array('delete_volumes', $input['selectedActions'], true);

        if ($resource instanceof NodeStack) {
            DeleteNodeStackJob::dispatch($resource->id, $request->user()->id, $deleteVolumes);

            return $this->toEnvironment($resolved);
        }
        if ($blocker = DeleteResource::blocker($resource)) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($blocker)]]);
        }
        DeleteNodeWorkloadJob::dispatch($resource->id, $request->user()->id, deleteVolumes: $deleteVolumes);

        return $this->toEnvironment($resolved);
    }

    /**
     * Livewire Danger::deleteFromCoolifyOnly().
     */
    public function deleteFromCoolifyOnly(Request $request): JsonResponse
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $this->authorize('delete', $resolved->resource);
        ensurePasswordConfirmation($request->input('password'));
        DeleteNodeWorkloadJob::dispatch($resolved->resource->id, $request->user()->id, deleteFromCoolifyOnly: true);

        return $this->toEnvironment($resolved);
    }

    private static function hasVolumes(NodeWorkload|NodeStack $resource): bool
    {
        return $resource->volumes()->exists()
            || ($resource instanceof NodeStack && $resource->workloads()->whereHas('volumes')->exists());
    }

    private function toEnvironment(ConfigurationResource $resolved): JsonResponse
    {
        return response()->json(['redirect' => route('project.resource.index', [
            'project_uuid' => $resolved->project->uuid,
            'environment_uuid' => $resolved->environment->uuid,
        ], absolute: false)]);
    }
}
