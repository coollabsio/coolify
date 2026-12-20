<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Shared\ResourceServerOperations;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Application;
use App\Models\StandaloneDocker;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;

/**
 * The Servers section (Livewire Project\Shared\Destination) of applications and databases:
 * components/resource/sections/Servers.svelte. Applications can run on additional servers; databases show only
 * their server. Applications show it on the Scaling page (ScalingSection), which also registers its routes here.
 */
class ServersSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        // Applications show the servers on the Scaling page (ScalingSection).
        return ['project.database.servers'];
    }

    public static function component(): string
    {
        return 'Servers';
    }

    public static function props(Model $resource, Request $request): array
    {
        $destination = $resource->destination;
        $primary = [
            'serverName' => (string) data_get($destination, 'server.name'),
            'serverAddress' => (string) data_get($destination, 'server.ip'),
            'serverUrl' => route('server.show', ['server_uuid' => data_get($destination, 'server.uuid')], absolute: false),
            'network' => (string) data_get($destination, 'network'),
            'restartLimit' => self::restartLimit($resource),
        ];

        if (! $resource instanceof Application) {
            return [
                'isApplication' => false,
                'primary' => [...$primary, 'status' => (string) $resource->realStatus()],
            ];
        }

        $parameters = $request->route()->parameters();
        $isCompose = $resource->build_pack === 'dockercompose';
        $additionalServersUnavailableReason = $resource->additionalServersUnavailableReason();

        return [
            'isApplication' => true,
            'canUpdate' => Gate::allows('update', $resource),
            'canDeploy' => Gate::allows('deploy', $resource),
            'isCompose' => $isCompose,
            'additionalServersUnavailableReason' => $additionalServersUnavailableReason,
            'primary' => [
                ...$primary,
                'status' => (string) $resource->status,
                'networkId' => (int) data_get($destination, 'id'),
                'serverId' => (int) data_get($destination, 'server.id'),
            ],
            'additional' => $resource->additional_networks->map(fn ($network): array => [
                'id' => (int) $network->id,
                'serverId' => (int) data_get($network, 'server.id'),
                'serverName' => (string) data_get($network, 'server.name'),
                'serverAddress' => (string) data_get($network, 'server.ip'),
                'serverUrl' => route('server.show', ['server_uuid' => data_get($network, 'server.uuid')], absolute: false),
                'network' => (string) data_get($network, 'network'),
                'status' => (string) data_get($network, 'pivot.status'),
            ])->values()->all(),
            // Destination::loadData() runs on every render, also for compose applications that do not show the list.
            'networks' => $additionalServersUnavailableReason !== null ? [] : ResourceServerOperations::for($resource)->availableNetworks()
                ->map(fn (StandaloneDocker $network): array => [
                    'id' => (int) $network->id,
                    'serverId' => (int) data_get($network, 'server.id'),
                    'serverName' => (string) data_get($network, 'server.name'),
                    'serverAddress' => (string) data_get($network, 'server.ip'),
                    'name' => (string) $network->name,
                ])->values()->all(),
            'urls' => [
                'stop' => route('project.application.scaling.stop', $parameters, absolute: false),
                'redeploy' => route('project.application.scaling.redeploy', $parameters, absolute: false),
                'promote' => route('project.application.scaling.promote', $parameters, absolute: false),
                'add' => route('project.application.scaling.add', $parameters, absolute: false),
                'remove' => route('project.application.scaling.remove', $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'application') {
            return;
        }
        Route::post('/scaling/stop', [self::class, 'stop'])->name('project.application.scaling.stop');
        Route::post('/scaling/redeploy', [self::class, 'redeploy'])->name('project.application.scaling.redeploy');
        Route::post('/scaling/promote', [self::class, 'promote'])->name('project.application.scaling.promote');
        Route::post('/scaling/add', [self::class, 'add'])->name('project.application.scaling.add');
        Route::post('/scaling/remove', [self::class, 'remove'])->name('project.application.scaling.remove');
    }

    /**
     * Livewire Destination::stop().
     */
    public function stop(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('deploy', $resource);
        $request->validate(['serverId' => ['required', 'integer']]);

        return $this->attempt(function () use ($resource, $request): JsonResponse {
            ResourceServerOperations::for($resource)->stop($request->integer('serverId'));

            return SectionResponse::toasts([]);
        });
    }

    /**
     * Livewire Destination::redeploy(): answers the deployment page as `redirect`.
     */
    public function redeploy(Request $request): JsonResponse
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $resource = $resolved->resource;
        $this->authorize('deploy', $resource);
        $request->validate(['networkId' => ['required', 'integer'], 'serverId' => ['required', 'integer']]);

        return $this->attempt(function () use ($resolved, $resource, $request): JsonResponse {
            $result = ResourceServerOperations::for($resource)->redeploy($request->integer('networkId'), $request->integer('serverId'));
            if (isset($result['toast'])) {
                return SectionResponse::toasts([$result['toast']]);
            }

            return SectionResponse::toasts([], ['redirect' => route('project.application.deployment.show', [
                ...$resolved->routeParameters(),
                'deployment_uuid' => $result['deployment_uuid'],
            ], absolute: false)]);
        });
    }

    /**
     * Livewire Destination::promote().
     */
    public function promote(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $request->validate(['networkId' => ['required', 'integer'], 'serverId' => ['required', 'integer']]);

        return $this->attempt(fn (): JsonResponse => SectionResponse::toasts(array_filter([
            ResourceServerOperations::for($resource)->promote($request->integer('networkId'), $request->integer('serverId')),
        ])));
    }

    /**
     * Livewire Destination::addServer(). The server must be one that the user may place resources on.
     */
    public function add(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $request->validate(['networkId' => ['required', 'integer'], 'serverId' => ['required', 'integer']]);

        return $this->attempt(fn (): JsonResponse => SectionResponse::toasts(array_filter([
            ResourceServerOperations::for($resource)->add($request->integer('networkId'), $request->integer('serverId')),
        ])));
    }

    /**
     * Livewire Destination::removeServer(): the ModalConfirmation contract (lib/confirmation.ts).
     */
    public function remove(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $request->validate(['networkId' => ['required', 'integer'], 'serverId' => ['required', 'integer']]);
        ensurePasswordConfirmation($request->input('password'));

        try {
            $toast = ResourceServerOperations::for($resource)->remove($request->integer('networkId'), $request->integer('serverId'));
        } catch (ModelNotFoundException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())]]);
        }
        if ($toast) {
            return response()->json(['toast' => ['type' => $toast[0], 'title' => $toast[1], 'description' => $toast[2] ?? '']]);
        }

        return response()->json([]);
    }

    /**
     * handleError(): an exception is an error toast; a missing record is a 404.
     *
     * @param  callable(): JsonResponse  $operation
     */
    private function attempt(callable $operation): JsonResponse
    {
        try {
            return $operation();
        } catch (ModelNotFoundException|HttpExceptionInterface|AuthorizationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }
    }

    /**
     * components/application/restart-limit-warning.blade.php: the restart count when Coolify stopped the container.
     *
     * @return array{count: int}|null
     */
    private static function restartLimit(Model $resource): ?array
    {
        if (! method_exists($resource, 'stoppedAfterRestartLimit') || ! $resource->stoppedAfterRestartLimit()) {
            return null;
        }
        $restartLimit = method_exists($resource, 'restartLimitMaximum') ? $resource->restartLimitMaximum() : ($resource->max_restart_count ?? 0);

        return ['count' => (int) max($resource->restart_count ?? 0, $restartLimit)];
    }
}
