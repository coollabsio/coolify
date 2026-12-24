<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Shared\CloneResource;
use App\Actions\Shared\CloneVolumeDataWithSourceStopped;
use App\Actions\Shared\ExportResourceConfig;
use App\Actions\Shared\MigrateResourceToDestination;
use App\Actions\Shared\MoveResourceToEnvironment;
use App\Actions\Shared\ResourceOperationTargets;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\Project;
use App\Models\Server;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\ValidationException;

/**
 * The Resource operations section (Livewire Project\Shared\ResourceOperations) of applications, databases, and
 * services: components/resource/sections/ResourceOperations.svelte. Clone, migrate (dev only), and move a resource.
 * Every target (environment, destination) is looked up in the team of the resource, and the server of a destination
 * must allow `placeResource`.
 */
class ResourceOperationsSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.application.resource-operations', 'project.database.resource-operations', 'project.service.resource-operations'];
    }

    public static function component(): string
    {
        return 'ResourceOperations';
    }

    public static function props(Model $resource, Request $request): array
    {
        $canUpdate = Gate::allows('update', $resource);
        $type = str($request->route()->getName())->after('project.')->before('.')->value();
        $parameters = $request->route()->parameters();
        $props = [
            'canUpdate' => $canUpdate,
            // ResourceOperations::render() $isTeamAdmin: the "Export as coolify.json" section.
            'exportUrl' => ExportResourceConfig::allows($request->user(), $resource)
                ? route("project.{$type}.resource-operations.export", $parameters, absolute: false)
                : null,
        ];
        if (! $canUpdate) {
            return $props;
        }

        // Livewire ResourceOperations::mount().
        $teamId = ResourceOperationTargets::teamId($resource);
        $projects = Project::query()->where('team_id', $teamId)->orderByRaw('LOWER(name)')->with('environments')->get();
        $servers = Server::query()->where('team_id', $teamId)->get();
        $placeable = $servers->reject(fn (Server $server) => $server->isBuildServer())
            ->filter(fn (Server $server) => Gate::allows('placeResource', $server))
            ->values();

        return [
            ...$props,
            'isDev' => isDev(),
            'current' => [
                'projectId' => (int) $resource->environment->project->id,
                'environmentId' => (int) $resource->environment->id,
                'serverId' => (int) $resource->destination->server->id,
                'destinationUuid' => (string) $resource->destination->uuid,
            ],
            'servers' => $placeable->map(fn (Server $server): array => [
                'id' => (int) $server->id,
                'name' => (string) $server->name,
                'ip' => (string) $server->ip,
                'isFunctional' => (bool) $server->isFunctional(),
                'destinations' => $server->destinations()->map(fn ($destination): array => [
                    'id' => (int) $destination->id,
                    'uuid' => (string) $destination->uuid,
                    'name' => (string) $destination->name,
                ])->values()->all(),
            ])->all(),
            'buildServers' => $servers->filter(fn (Server $server) => $server->isBuildServer())
                ->map(fn (Server $server): array => ['id' => (int) $server->id, 'name' => (string) $server->name])
                ->values()->all(),
            'projects' => $projects->map(fn (Project $project): array => [
                'id' => (int) $project->id,
                'name' => (string) $project->name,
                'environments' => $project->environments->map(fn (Environment $environment): array => [
                    'id' => (int) $environment->id,
                    'name' => (string) $environment->name,
                ])->values()->all(),
            ])->all(),
            // The Move to cluster card (Livewire Project\Shared\MoveToCluster), null when it does not show.
            'moveToCluster' => MoveToClusterController::props($resource, $request->user(), $type, $parameters),
            'urls' => [
                'clone' => route("project.{$type}.resource-operations.clone", $parameters, absolute: false),
                'migrate' => route("project.{$type}.resource-operations.migrate", $parameters, absolute: false),
                'move' => route("project.{$type}.resource-operations.move", $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/resource-operations/clone', [self::class, 'clone'])->name("project.{$type}.resource-operations.clone");
        Route::post('/resource-operations/migrate', [self::class, 'migrate'])->name("project.{$type}.resource-operations.migrate");
        Route::post('/resource-operations/move', [self::class, 'move'])->name("project.{$type}.resource-operations.move");
        Route::post('/resource-operations/export', [self::class, 'export'])->name("project.{$type}.resource-operations.export");
        MoveToClusterController::routes($type);
    }

    /**
     * Livewire ResourceOperations::downloadExport(): the coolify.json file of the resource, for team admins.
     */
    public function export(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('view', $resource);

        return response()->json(['file' => ExportResourceConfig::run($request->user(), $resource)]);
    }

    /**
     * Livewire ResourceOperations::cloneTo(): answers the configuration page of the clone as `redirect`.
     */
    public function clone(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $request->validate([
            'destinationUuid' => ['required', 'string'],
            'environmentId' => ['nullable', 'integer'],
            'cloneVolumeData' => ['boolean'],
        ]);
        $cloneVolumeData = $request->boolean('cloneVolumeData');

        return $this->attempt(function () use ($request, $resource, $cloneVolumeData): JsonResponse {
            if ($cloneVolumeData) {
                $this->authorize(CloneVolumeDataWithSourceStopped::sourceAbility($resource), $resource);
            }
            $environment = $resource->environment;
            if ($request->filled('environmentId')) {
                $environment = ResourceOperationTargets::environment($resource, $request->integer('environmentId'));
                if (! $environment) {
                    return SectionResponse::error('Environment not found.');
                }
            }
            $this->authorize('createAnyResource', [$environment]);
            if ((int) $environment->id !== (int) $resource->environment_id) {
                EnvironmentVariable::authorizeSharedVariableReferencesInEnvironment($resource, $environment);
            }
            $destination = ResourceOperationTargets::destination($resource, (string) $request->input('destinationUuid'));
            if (! $destination) {
                return SectionResponse::error('Destination not found.');
            }
            if (! $destination->server->canHostResources()) {
                return SectionResponse::error('The selected server cannot host resources.');
            }

            $clone = CloneResource::run($resource, $destination, $environment, $cloneVolumeData);
            $environment->loadMissing('project');

            return SectionResponse::toasts([], [
                'redirect' => $clone ? ResourceOperationTargets::configurationUrl($clone, $environment->project->uuid, $environment->uuid) : null,
            ]);
        });
    }

    /**
     * Livewire ResourceOperations::moveTo().
     */
    public function move(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $request->validate(['environmentId' => ['required', 'integer']]);

        return $this->attempt(function () use ($request, $resource): JsonResponse {
            $environment = ResourceOperationTargets::environment($resource, $request->integer('environmentId'));
            if (! $environment) {
                return SectionResponse::error('Environment not found.');
            }
            $this->authorize('createAnyResource', [$environment]);
            MoveResourceToEnvironment::run($resource, $environment);
            $environment->loadMissing('project');

            return SectionResponse::toasts([], [
                'redirect' => ResourceOperationTargets::configurationUrl($resource, $environment->project->uuid, $environment->uuid),
            ]);
        });
    }

    /**
     * Livewire ResourceOperations::migrateTo(): the resource stays in its environment.
     */
    public function migrate(Request $request): JsonResponse
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $resource = $resolved->resource;
        $this->authorize('update', $resource);
        $request->validate([
            'destinationUuid' => ['required', 'string'],
            'migrateVolumeData' => ['boolean'],
        ]);

        return $this->attempt(function () use ($request, $resolved, $resource): JsonResponse {
            $destination = ResourceOperationTargets::destination($resource, (string) $request->input('destinationUuid'));
            if (! $destination) {
                return SectionResponse::error('Destination not found.');
            }
            try {
                $result = MigrateResourceToDestination::run($resource, $destination, $request->boolean('migrateVolumeData', true));
            } catch (ValidationException $e) {
                return SectionResponse::error(collect($e->errors())->flatten()->first() ?? $e->getMessage());
            }

            return SectionResponse::toasts([['success', 'Success', $result['message']]], [
                'redirect' => ResourceOperationTargets::configurationUrl($resource, $resolved->project->uuid, $resolved->environment->uuid),
            ]);
        });
    }

    /**
     * handleError(): an exception (also a denied authorization inside the operation) is an error toast; a missing
     * record is a 404.
     *
     * @param  callable(): JsonResponse  $operation
     */
    private function attempt(callable $operation): JsonResponse
    {
        try {
            return $operation();
        } catch (ModelNotFoundException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }
    }
}
