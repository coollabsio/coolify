<?php

namespace App\Http\Controllers\Web\Server;

use App\Http\Controllers\Controller;
use App\Models\Application;
use App\Models\Server;
use App\Models\Service;
use App\Services\ImageScan\ResourceScans;
use App\Services\ImageScan\VulnerabilityMarkers;
use App\Support\RemembersCanvasView;
use App\Support\ServerLayout;
use App\Support\ValidationPatterns;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the resources page of a server (Livewire\Server\Resources). The page sorts,
 * searches, and pages the rows in the browser. The unmanaged containers come from the server over SSH, only when
 * the user opens that tab, as on the Livewire page.
 */
class ServerResourcesController extends Controller
{
    use RemembersCanvasView;

    public function show(Request $request, string $server_uuid): Response|RedirectResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->first();
        if (is_null($server)) {
            return redirect()->route('server.index');
        }
        $this->authorize('view', $server);
        if ($this->prefersCanvasView('server_resources')) {
            return redirect()->route('server.canvas', ['server_uuid' => $server->uuid]);
        }

        return Inertia::render('Server/Resources', [
            'title' => Str::limit($server->name, 10).' > Server Resources | Coolify',
            ...ServerLayout::props($server, $request),
            // Reloaded on "Refresh" and on ApplicationStatusChanged: router.reload({ only: ['resources'] }).
            'resources' => fn (): array => $this->managedRows($server),
            'canUpdate' => Gate::allows('update', $server),
            'urls' => [
                'list' => route('server.resources', ['server_uuid' => $server->uuid], absolute: false),
                'canvas' => route('server.canvas', ['server_uuid' => $server->uuid], absolute: false),
                'unmanaged' => route('server.resources.unmanaged', ['server_uuid' => $server->uuid], absolute: false),
                'containerAction' => route('server.resources.unmanaged.action', ['server_uuid' => $server->uuid], absolute: false),
            ],
        ]);
    }

    /**
     * Livewire Resources::loadUnmanagedContainers(): the containers of the server without the coolify.managed label.
     *
     * @return JsonResponse {containers: list<array{id: string, name: string, image: string, state: string, stateLabel: string}>}
     */
    public function unmanaged(string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        try {
            $this->authorize('view', $server);

            return response()->json(['containers' => $this->unmanagedRows($server)]);
        } catch (\Throwable $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }
    }

    /**
     * Livewire Resources::startUnmanaged(), stopUnmanaged(), and restartUnmanaged(), then the containers again.
     *
     * @return JsonResponse {message: string, containers: list<array<string, string>>} or 422 {message}
     */
    public function containerAction(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $action = $request->input('action');
        $id = $request->input('id');
        try {
            $this->authorize('update', $server);
            if (! is_string($id) || ! ValidationPatterns::isValidContainerName($id)) {
                return response()->json(['message' => 'Invalid container identifier.'], 422);
            }
            $message = match ($action) {
                'start' => 'Container started.',
                'stop' => 'Container stopped.',
                'restart' => 'Container restarted.',
                default => null,
            };
            if ($message === null) {
                return response()->json(['message' => 'Invalid container action.'], 422);
            }
            match ($action) {
                'start' => $server->startUnmanaged($id),
                'stop' => $server->stopUnmanaged($id),
                'restart' => $server->restartUnmanaged($id),
            };

            return response()->json(['message' => $message, 'containers' => $this->unmanagedRows($server)]);
        } catch (\Throwable $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }
    }

    /**
     * The managed resources in the Livewire order before sorting (applications, databases, services).
     *
     * @return list<array<string, mixed>>
     */
    private function managedRows(Server $server): array
    {
        $server->refresh();
        $resources = $server->definedResources()->values();
        $markers = VulnerabilityMarkers::for($resources);

        return $resources->map(function ($resource) use ($markers): array {
            $status = (string) data_get($resource, 'status', 'unknown');
            $restartLimit = null;
            if (method_exists($resource, 'stoppedAfterRestartLimit') && $resource->stoppedAfterRestartLimit()) {
                // components/application/restart-limit-warning.blade.php
                $maximum = method_exists($resource, 'restartLimitMaximum') ? $resource->restartLimitMaximum() : ($resource->max_restart_count ?? 0);
                $restartLimit = max($resource->restart_count ?? 0, $maximum);
            }

            return [
                'key' => $resource->type().'-'.$resource->uuid,
                'name' => (string) $resource->name,
                'url' => $resource->link(),
                'project' => (string) data_get($resource->project(), 'name'),
                'environment' => (string) data_get($resource, 'environment.name'),
                'type' => (string) $resource->type(),
                'typeLabel' => Str::headline($resource->type()),
                'status' => $status,
                'statusLabel' => Str::headline($status),
                'statusType' => str($status)->contains('running') ? (str($status)->contains('unhealthy') ? 'warning' : 'success') : (str($status)->contains(['failed', 'exited']) ? 'error' : 'neutral'),
                'restartLimitCount' => $restartLimit,
                'logo' => resource_logo($resource),
                'icon' => match (true) {
                    $resource instanceof Application => 'browser-code',
                    $resource instanceof Service => 'layers',
                    default => 'database',
                },
                'marker' => $markers[ResourceScans::key($resource)] ?? null,
            ];
        })->all();
    }

    /**
     * @return list<array{id: string, name: string, image: string, state: string, stateLabel: string}>
     */
    private function unmanagedRows(Server $server): array
    {
        return $server->loadUnmanagedContainers()
            ->map(function ($container): array {
                $state = (string) data_get($container, 'State', 'unknown');

                return [
                    'id' => (string) data_get($container, 'ID'),
                    'name' => (string) data_get($container, 'Names'),
                    'image' => (string) data_get($container, 'Image'),
                    'state' => $state,
                    'stateLabel' => Str::headline($state),
                ];
            })
            ->values()
            ->all();
    }
}
