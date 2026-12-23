<?php

namespace App\Http\Controllers\Web\Destination;

use App\Actions\Destination\DeleteDestination;
use App\Actions\Destination\UpdateDestination;
use App\Http\Controllers\Controller;
use App\Models\Application;
use App\Models\BaseModel;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the destination pages: "General" and "Danger Zone" (Livewire\Destination\Show),
 * and "Resources" (Livewire\Destination\Resources).
 */
class DestinationShowController extends Controller
{
    /**
     * Same lookup and authorization as Livewire\Destination\Show::mount(): a destination of another team redirects to
     * the list, and a user who may not view it gets 403.
     */
    public function show(Request $request, string $destination_uuid): Response|RedirectResponse
    {
        $destination = find_destination_for_current_team($destination_uuid);
        if (! $destination) {
            return redirect()->route('destination.index');
        }
        try {
            $this->authorize('view', $destination);
        } catch (AuthorizationException) {
            abort(403);
        }
        $user = $request->user();

        return Inertia::render('Destination/Show', [
            'title' => "{$destination->name} | Destination | Coolify",
            ...$this->layoutProps($request, $destination),
            'section' => $request->routeIs('destination.danger') ? 'danger' : 'general',
            'destination' => [
                'uuid' => $destination->uuid,
                'name' => $destination->name,
                'network' => $destination->network,
                'serverIp' => $destination->server->ip,
                'isStandalone' => $destination instanceof StandaloneDocker,
            ],
            'canUpdate' => $user?->can('update', $destination) ?? false,
            'canDelete' => $user?->can('delete', $destination) ?? false,
            'swarmDeprecation' => $destination instanceof StandaloneDocker ? null : config('deprecations.swarm'),
            'urls' => [
                'update' => route('destination.update', ['destination_uuid' => $destination->uuid], absolute: false),
                'delete' => route('destination.destroy', ['destination_uuid' => $destination->uuid], absolute: false),
            ],
        ]);
    }

    /**
     * Same lookup as Livewire\Destination\Resources::mount(): only a standalone Docker network has resources.
     */
    public function resources(Request $request, string $destination_uuid): Response|RedirectResponse
    {
        $destination = find_destination_for_current_team($destination_uuid);
        if (! $destination) {
            return redirect()->route('destination.index');
        }
        if (! $destination instanceof StandaloneDocker) {
            return redirect()->route('destination.show', ['destination_uuid' => $destination->uuid]);
        }

        $rows = [];
        foreach ([
            $destination->applications,
            $destination->services,
            $destination->postgresqls,
            $destination->redis,
            $destination->mongodbs,
            $destination->mysqls,
            $destination->mariadbs,
            $destination->keydbs,
            $destination->dragonflies,
            $destination->clickhouses,
            $destination->influxdbs,
            $destination->sqlites,
        ] as $group) {
            foreach ($group as $resource) {
                $rows[] = $this->resourceRow($resource);
            }
        }

        $layoutProps = $this->layoutProps($request, $destination);
        $layoutProps['layout']['subtitle'] = 'Applications, databases, and services on this network';

        return Inertia::render('Destination/Resources', [
            'title' => "{$destination->name} Resources | Coolify",
            ...$layoutProps,
            'resources' => $rows,
        ]);
    }

    /**
     * Livewire\Destination\Show::submit(). Like Livewire (handleError), every failure is an error toast.
     */
    public function update(Request $request, string $destination_uuid): JsonResponse
    {
        $destination = find_destination_for_current_team($destination_uuid);
        abort_unless($destination, 404);

        try {
            $this->authorize('update', $destination);
            // Like a Livewire update, the name is not trimmed and an empty name stays '' (the property is a string).
            $payload = json_decode($request->getContent(), true);
            $name = is_array($payload) && is_scalar($payload['name'] ?? null) ? (string) $payload['name'] : '';
            $validator = Validator::make(['name' => $name], ['name' => UpdateDestination::NAME_RULES]);
            if ($validator->fails()) {
                // The #[Validate] attribute of the Livewire property also shows the message below the field.
                return response()->json([
                    'errors' => ['name' => $validator->errors()->first('name')],
                    'toasts' => [['error', null, e((new ValidationException($validator))->getMessage())]],
                ]);
            }
            UpdateDestination::run($destination, $name);
        } catch (\Throwable $e) {
            return response()->json(['toasts' => [['error', null, e($e->getMessage())]]]);
        }

        return response()->json([
            'name' => $destination->name,
            'toasts' => [['success', null, 'Destination saved.']],
        ]);
    }

    /**
     * Livewire\Destination\Show::delete(), in the contract of components/ui/ModalConfirmation.svelte (no password).
     */
    public function destroy(string $destination_uuid): JsonResponse
    {
        $destination = find_destination_for_current_team($destination_uuid);
        abort_unless($destination, 404);

        try {
            $this->authorize('delete', $destination);
            $error = DeleteDestination::run($destination);
        } catch (\Throwable $e) {
            $error = e($e->getMessage());
        }
        if ($error !== null) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => $error]]);
        }

        return response()->json(['redirect' => route('destination.index', absolute: false)]);
    }

    /**
     * The settings menu of livewire/destination/sidebar.blade.php (components/main-nav-menu.blade.php).
     *
     * @return array{menu: list<array{label: string, href: string, icon: string, active: bool}>, searchItems: array<int, mixed>, navContext: list<array{depth: int, label: string, backTitle: string, name: string}>}
     */
    private function layoutProps(Request $request, StandaloneDocker|SwarmDocker $destination): array
    {
        $parameters = ['destination_uuid' => $destination->uuid];
        $items = collect([
            ['label' => 'General', 'route' => 'destination.show', 'icon' => 'settings'],
            $destination instanceof StandaloneDocker ? ['label' => 'Resources', 'route' => 'destination.resources', 'icon' => 'grid'] : null,
            ['label' => 'Danger Zone', 'route' => 'destination.danger', 'icon' => 'danger'],
        ])->filter()->values();

        return [
            'layout' => [
                'name' => $destination->name,
                'subtitle' => $destination instanceof StandaloneDocker
                    ? 'Docker network on '.data_get($destination, 'server.name', 'server')
                    : 'Deprecated Docker Swarm network',
                'menu' => $items->map(fn (array $item): array => [
                    'label' => $item['label'],
                    'href' => route($item['route'], $parameters),
                    'icon' => $item['icon'],
                    'active' => $request->routeIs($item['route']),
                ])->all(),
                'searchItems' => settingsSearchItems(['Destination' => $items], $parameters),
            ],
            'navContext' => [['depth' => 0, 'label' => 'Destinations', 'backTitle' => 'Back to Integrations', 'name' => $destination->name]],
        ];
    }

    /**
     * Livewire\Destination\Resources::resourceRow().
     *
     * @return array{uuid: string, type: string, name: string, project: string|null, environment: string|null, url: string|null, search: string}
     */
    private function resourceRow(BaseModel $resource): array
    {
        $type = match (true) {
            $resource instanceof Application => 'application',
            $resource instanceof Service => 'service',
            default => 'database',
        };
        $environment = $resource->environment;
        $project = $environment?->project;
        $url = ($project && $environment)
            ? route("project.{$type}.configuration", [
                'project_uuid' => $project->uuid,
                'environment_uuid' => $environment->uuid,
                "{$type}_uuid" => $resource->uuid,
            ])
            : null;

        return [
            'uuid' => $resource->uuid,
            'type' => $type,
            'name' => $resource->name,
            'project' => $project?->name,
            'environment' => $environment?->name,
            'url' => $url,
            'search' => strtolower(implode(' ', array_filter([$type, $resource->name, $project?->name, $environment?->name]))),
        ];
    }
}
