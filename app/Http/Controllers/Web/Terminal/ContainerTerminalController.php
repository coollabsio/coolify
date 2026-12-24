<?php

namespace App\Http\Controllers\Web\Terminal;

use App\Actions\Terminal\IssueTerminalSession;
use App\Actions\Terminal\ListTerminalContainers;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\ResourceConfigurationController;
use App\Http\Controllers\Web\Resource\ResourceLayout;
use App\Models\Application;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Server;
use App\Models\Service;
use App\Support\ServerLayout;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;
use Throwable;

/**
 * The Svelte (Inertia) version of the terminal pages of applications, databases, services, and servers
 * (Livewire Project\Shared\ExecuteContainerCommand with Project\Shared\Terminal).
 *
 * The routes of the pages have the can.access.terminal middleware. The container list and the session start are
 * JSON endpoints under terminal/{type}/{uuid}, not under the project or server route, so SwitchToResourceTeam does
 * not switch the session team. Like the Livewire component after mount, they need `view` on the resource and admin
 * in the team of the resource; the token itself comes from IssueTerminalSession (canAccessTerminal, the server in
 * the session team, terminal access enabled), as in Livewire.
 */
class ContainerTerminalController extends Controller
{
    public function resource(Request $request): Response
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $resource = $resolved->resource;
        $this->authorize('view', $resource);
        $routeName = (string) $request->route()?->getName();
        $parameters = ['type' => $resolved->type, 'uuid' => $resource->uuid];

        return Inertia::render('Resource/Terminal', [
            'title' => Str::limit((string) $resource->name, 10).' > Terminal | Coolify',
            'resource' => ResourceConfigurationController::resourceProp($resolved),
            'layout' => fn () => ResourceLayout::props($resolved, $request, $routeName),
            'navContext' => [['depth' => 0, 'label' => 'Dashboard', 'backTitle' => 'Back to the main menu', 'name' => $resource->name]],
            'breadcrumbs' => fn () => ResourceLayout::breadcrumbs($resolved),
            'terminal' => [
                'config' => self::config(),
                'urls' => [
                    'containers' => route('terminal.container.containers', $parameters, absolute: false),
                    'connect' => route('terminal.container.connect', $parameters, absolute: false),
                    'keepAlive' => route('terminal.auth', absolute: false),
                ],
            ],
        ]);
    }

    public function server(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->where('uuid', $server_uuid)->firstOrFail();
        $this->authorize('view', $server);

        return Inertia::render('Server/Terminal', [
            'title' => Str::limit((string) $server->name, 10).' > Terminal | Coolify',
            ...ServerLayout::props($server, $request),
            'terminal' => [
                'config' => self::config(),
                'serverName' => (string) $server->name,
                'available' => $server->isTerminalEnabled() && $server->isFunctional(),
                'urls' => [
                    'connect' => route('terminal.container.connect', ['type' => 'server', 'uuid' => $server->uuid], absolute: false),
                    'keepAlive' => route('terminal.auth', absolute: false),
                ],
            ],
        ]);
    }

    /**
     * ExecuteContainerCommand::loadContainers(): the running containers of the resource that a terminal can open.
     */
    public function containers(Request $request, string $type, string $uuid): JsonResponse
    {
        $resource = $this->terminalResource($request, $type, $uuid);
        $containers = ListTerminalContainers::run($resource, $this->servers($resource));

        return response()->json([
            'containers' => $containers->map(fn (array $container): array => [
                'value' => ListTerminalContainers::target($container),
                'label' => ListTerminalContainers::label($container),
                'name' => (string) data_get($container, 'container.Names'),
                'server' => (string) data_get($container, 'server.name'),
            ])->values()->all(),
        ]);
    }

    /**
     * ExecuteContainerCommand::connectToContainer() / connectToServer(), then Terminal::sendTerminalCommand() (and
     * Terminal::setMode() with `mode`): answers the terminal token, or the message of the failed start.
     */
    public function connect(Request $request, string $type, string $uuid): JsonResponse
    {
        $validated = $request->validate([
            'target' => ['nullable', 'string', 'max:512'],
            'mode' => ['nullable', 'string', 'in:shell,attach'],
        ]);
        $mode = $validated['mode'] ?? null;

        try {
            $this->authorize('canAccessTerminal');
            if ($type === 'server') {
                $server = Server::ownedByCurrentTeam()->where('uuid', $uuid)->firstOrFail();
                $this->authorize('view', $server);
                if ($server->isForceDisabled()) {
                    throw new \RuntimeException('Server is disabled.');
                }

                return self::issue($request, false, (string) $server->name, (string) $server->uuid, null);
            }

            $resource = $this->terminalResource($request, $type, $uuid);
            $target = (string) ($validated['target'] ?? '');
            if ($target === '') {
                return $this->failed('Please select a container.');
            }
            // Validate container name format
            if (! ValidationPatterns::isValidContainerName(str($target)->after(':')->value())) {
                throw new \InvalidArgumentException('Invalid container name format');
            }

            // Verify the container is one of the running containers of this resource
            $container = ListTerminalContainers::run($resource, $this->servers($resource))
                ->first(fn (array $candidate): bool => ListTerminalContainers::target($candidate) === $target);
            if (is_null($container)) {
                throw new \RuntimeException('Container not found.');
            }

            if ($resource instanceof NodeWorkload || $resource instanceof NodeStack) {
                ListTerminalContainers::authorizeClusterContainer($resource, $container);

                return self::issue($request, true, (string) data_get($container, 'container.Names'), (string) data_get($container, 'server.uuid'), $mode, 'node');
            }

            // Verify server ownership and status
            $server = data_get($container, 'server');
            if (! $server instanceof Server) {
                throw new \RuntimeException('Invalid server configuration.');
            }
            $this->authorize('view', $server);
            if ($server->isForceDisabled()) {
                throw new \RuntimeException('Server is disabled.');
            }

            // Additional ownership verification based on resource type
            $resourceServer = $resource instanceof Service ? $resource->server : $resource->destination->server;
            $additionalServers = $resource instanceof Application ? $resource->additional_servers : collect();
            if ($server->id !== $resourceServer->id && ! $additionalServers->contains('id', $server->id)) {
                throw new \RuntimeException('Server ownership verification failed.');
            }

            return self::issue($request, true, (string) data_get($container, 'container.Names'), (string) $server->uuid, $mode);
        } catch (Throwable $e) {
            return $this->failed(IssueTerminalSession::sessionFailureMessage($e));
        }
    }

    /**
     * The websocket address of the terminal server (window.terminalConfig of livewire/project/shared/terminal.blade.php).
     *
     * @return array{protocol: string, host: string, port: string}
     */
    public static function config(): array
    {
        return [
            'protocol' => (string) config('constants.terminal.protocol'),
            'host' => (string) config('constants.terminal.host'),
            'port' => (string) config('constants.terminal.port'),
        ];
    }

    /**
     * Terminal::sendTerminalCommand(): the token, or the failure, with the state of the mode selector.
     */
    public static function issue(Request $request, bool $isContainer, string $identifier, string $serverUuid, ?string $mode, string $targetType = 'server'): JsonResponse
    {
        $result = IssueTerminalSession::run($request->user(), $isContainer, $identifier, $serverUuid, $mode, client_ip($request), $request->userAgent(), $targetType);

        return response()->json([
            'token' => $result['token'],
            'error' => $result['error'],
            'target' => $result['target'],
            'mode' => $result['mode'],
            'hasShell' => $result['hasShell'],
            'attachAvailable' => $result['attachAvailable'],
        ]);
    }

    private function failed(string $message): JsonResponse
    {
        return response()->json(['token' => null, 'error' => $message, 'target' => false, 'mode' => null, 'hasShell' => null, 'attachAvailable' => null]);
    }

    /**
     * ExecuteContainerCommand::authorizeTerminalOfResource(): `view` on the resource and admin in its team (the
     * session team can differ after a switch in another tab).
     */
    private function terminalResource(Request $request, string $type, string $uuid): Model
    {
        $isCluster = in_array($type, ['cluster-application', 'cluster-stack'], true);
        abort_if($isCluster && ! nodesEnabled(), 404);
        $resource = ConfigurationResource::fromUuid($type, $uuid, $request->user())->resource;
        $this->authorize('view', $resource);
        // team() of a cluster stack is a relation, so read the column.
        $teamId = $isCluster ? $resource->team_id : $resource->team()?->id;
        abort_unless(! is_null($teamId) && $request->user()->isAdminOfTeam((int) $teamId), 403, 'Access to terminal functionality is restricted to team administrators');

        return $resource;
    }

    /**
     * ExecuteContainerCommand::mount(): the functional servers of the resource, servers with terminal access first.
     * A cluster resource has none: ListTerminalContainers finds its Nodes.
     *
     * @return Collection<int, Server>
     */
    private function servers(Model $resource): Collection
    {
        $servers = collect();
        if ($resource instanceof NodeWorkload || $resource instanceof NodeStack) {
            return $servers;
        }
        if ($resource instanceof Application) {
            if ($resource->destination->server->isFunctional()) {
                $servers->push($resource->destination->server);
            }
            foreach ($resource->additional_servers as $server) {
                if ($server->isFunctional()) {
                    $servers->push($server);
                }
            }
        } elseif ($resource instanceof Service) {
            if ($resource->server->isFunctional()) {
                $servers->push($resource->server);
            }
        } elseif ($resource->destination->server->isFunctional()) {
            $servers->push($resource->destination->server);
        }

        return $servers->sortByDesc(fn (Server $server) => $server->isTerminalEnabled())->values();
    }
}
