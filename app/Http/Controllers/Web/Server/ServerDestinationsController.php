<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Destination\CreateDockerDestination;
use App\Actions\Server\AddServerNetworkDestination;
use App\Actions\Server\ScanServerNetworks;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithServerPage;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Support\ServerLayout;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the destinations page of a server (Livewire\Server\Destinations) and of its
 * "New Destination" dialog (Livewire\Destination\New\Docker with the server preselected).
 */
class ServerDestinationsController extends Controller
{
    use AnswersWithServerPage;

    /**
     * @param  array<string, string>  $errors  the field errors of the "New Destination" form
     */
    public function show(Request $request, string $server_uuid, array $errors = []): Response
    {
        $server = $this->server($server_uuid);
        $canUpdate = Gate::allows('update', $server);
        $swarmIds = $server->swarmDockers->pluck('id');

        $props = [
            'title' => Str::limit($server->name, 10).' > Destinations | Coolify',
            ...ServerLayout::props($server, $request),
            'isSwarm' => $server->isSwarm(),
            'swarmDeprecation' => $server->isSwarm() ? config('deprecations.swarm') : null,
            'isFunctional' => $server->isFunctional(),
            'canUpdate' => $canUpdate,
            'destinations' => $server->standaloneDockers->concat($server->swarmDockers)
                ->map(fn (StandaloneDocker|SwarmDocker $destination): array => [
                    'uuid' => $destination->uuid,
                    'network' => $destination->network,
                    // The Livewire page tells the type by the id only, so a standalone destination with the id of a
                    // Swarm destination shows as Swarm there too.
                    'isSwarm' => $swarmIds->contains($destination->id),
                    'url' => route('destination.show', ['destination_uuid' => $destination->uuid], absolute: false),
                ])
                ->values()
                ->all(),
            // @can('update', $server): the "+ Add" dialog.
            'create' => $canUpdate ? $this->createForm($server) : null,
            'urls' => [
                'scan' => route('server.destinations.scan', ['server_uuid' => $server->uuid], absolute: false),
                'add' => route('server.destinations.add', ['server_uuid' => $server->uuid], absolute: false),
            ],
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Server/Destinations', $props);
    }

    /**
     * Livewire Destinations::scan(): the Docker networks of the server that are no destination yet.
     *
     * @return JsonResponse {type: 'success'|'error', message: string, networks: list<string>}
     */
    public function scan(string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
        } catch (\Throwable $e) {
            return response()->json(['type' => 'error', 'message' => e($e->getMessage()), 'networks' => []]);
        }
        // A scan logs in over SSH outside the validation limit, so only on a validated server.
        if (! $server->isFunctional()) {
            return response()->json(['type' => 'error', 'message' => 'The server is not validated or not reachable. Validate it first.', 'networks' => []]);
        }
        $networks = ScanServerNetworks::run($server)->map(fn (array $network): string => (string) data_get($network, 'Name'))->values()->all();

        return response()->json([
            'type' => 'success',
            'message' => $networks === [] ? 'No new destinations found on this server.' : 'Scan done.',
            'networks' => $networks,
        ]);
    }

    /**
     * Livewire Destinations::add(): a scanned network as a destination. Livewire shows no toast on success.
     */
    public function add(Request $request, string $server_uuid): Response
    {
        $server = $this->server($server_uuid);
        $this->authorize('update', $server);
        $network = $request->input('network');
        if (Validator::make(['network' => $network], ['network' => CreateDockerDestination::NETWORK_RULES])->fails()) {
            return $this->answer($request, $server_uuid, 'Invalid network name.');
        }
        try {
            AddServerNetworkDestination::run($server, $network);
        } catch (\DomainException $e) {
            return $this->answer($request, $server_uuid, e($e->getMessage()));
        }

        return $this->show($this->pageRequest($request, 'server.destinations'), $server_uuid);
    }

    /**
     * Livewire Destination\New\Docker::submit() with the server of this page preselected: `update` on the chosen
     * server, which is a usable server of the team or this server. Opens the new destination.
     */
    public function store(Request $request, string $server_uuid): RedirectResponse|Response
    {
        $server = $this->server($server_uuid);
        // @can('update', $server) shows the dialog.
        $this->authorize('update', $server);

        // PostgreSQL refuses an ID that is not a bigint.
        $serverId = filter_var($request->input('serverId'), FILTER_VALIDATE_INT, FILTER_NULL_ON_FAILURE);
        $selectedServer = $serverId === $server->id ? $server : Server::isUsable()->whereKey($serverId)->first();
        if (! $selectedServer) {
            return $this->answer($request, $server_uuid, 'Server not found.');
        }

        try {
            $this->authorize('update', $selectedServer);
            $docker = CreateDockerDestination::run($selectedServer, $request->input('name'), $request->input('network'));
        } catch (ValidationException $e) {
            $this->flashToast('error', e($e->getMessage()));

            return $this->show($this->pageRequest($request, 'server.destinations'), $server_uuid,
                collect($e->errors())->map(fn (array $messages): string => $messages[0])->all());
        } catch (\Throwable $e) {
            return $this->answer($request, $server_uuid, $e instanceof UniqueConstraintViolationException
                ? 'Duplicate entry found. Please use a different name.'
                : e($e->getMessage()));
        }

        return redirect()->route('destination.show', $docker->uuid);
    }

    /**
     * Livewire Destination\New\Docker::mount($server_id): the usable servers of the team, plus this server when it
     * is not usable. This server is chosen.
     *
     * @return array{url: string, network: string, serverId: string, servers: list<array{value: string, label: string}>}
     */
    private function createForm(Server $server): array
    {
        $servers = Server::isUsable()->get();
        if (! $servers->contains('id', $server->id)) {
            $servers->push($server);
        }

        return [
            'url' => route('server.destinations.store', ['server_uuid' => $server->uuid], absolute: false),
            'network' => new_public_id(),
            'serverId' => (string) $server->id,
            'servers' => $servers->map(fn (Server $item): array => ['value' => (string) $item->id, 'label' => $item->name])->values()->all(),
        ];
    }

    private function server(string $serverUuid): Server
    {
        return Server::ownedByCurrentTeam()->whereUuid($serverUuid)->firstOrFail();
    }

    private function answer(Request $request, string $serverUuid, string $description): Response
    {
        $this->flashToast('error', $description);

        return $this->show($this->pageRequest($request, 'server.destinations'), $serverUuid);
    }
}
