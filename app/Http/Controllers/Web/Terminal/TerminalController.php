<?php

namespace App\Http\Controllers\Web\Terminal;

use App\Actions\Terminal\ListTerminalTargets;
use App\Http\Controllers\Controller;
use App\Models\Server;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the terminal page (Livewire Terminal\Index with Project\Shared\Terminal).
 * The routes have the can.access.terminal and access.team-wide middleware, like the Livewire page.
 */
class TerminalController extends Controller
{
    public function index(): Response
    {
        $this->authorize('canAccessTerminal');

        return Inertia::render('Terminal/Index', [
            'title' => 'Terminal | Coolify',
            'servers' => $this->serverOptions(ListTerminalTargets::servers()),
            'terminal' => [
                'config' => ContainerTerminalController::config(),
                'urls' => [
                    'targets' => route('terminal.targets', absolute: false),
                    'connect' => route('terminal.connect', absolute: false),
                    'keepAlive' => route('terminal.auth', absolute: false),
                ],
            ],
        ]);
    }

    /**
     * Index::loadContainers(): the servers and their running containers. Index::hydrate() needs admin in the team of
     * every listed server; the servers are in the session team, where canAccessTerminal needs admin.
     */
    public function targets(Request $request): JsonResponse
    {
        $this->authorize('canAccessTerminal');
        $servers = ListTerminalTargets::servers();
        abort_unless($servers->every(fn (Server $server) => $request->user()->isAdminOfTeam((int) $server->team_id)), 403, 'Access to terminal functionality is restricted to team administrators');

        // Like handleError() of the Livewire component: a server that does not answer shows an error, no containers.
        try {
            $containers = ListTerminalTargets::containers($servers)->map(fn (array $container): array => [
                'uuid' => (string) $container['uuid'],
                'name' => (string) $container['name'],
                'serverUuid' => (string) $container['server_uuid'],
            ])->values()->all();
            $error = null;
        } catch (\Exception $e) {
            $containers = [];
            $error = $e->getMessage();
        }

        return response()->json([
            'servers' => $this->serverOptions($servers),
            'containers' => $containers,
            'error' => $error,
        ]);
    }

    /**
     * Index::connectToContainer(), then Terminal::sendTerminalCommand() (and Terminal::setMode() with `mode`).
     * A target "{server uuid}:{container name}" is a container, any other a server. IssueTerminalSession checks that
     * the server is in the session team with terminal access, and that the container runs on it.
     */
    public function connect(Request $request): JsonResponse
    {
        $this->authorize('canAccessTerminal');
        $validated = $request->validate([
            'target' => ['required', 'string', 'max:512'],
            'mode' => ['nullable', 'string', 'in:shell,attach'],
        ]);
        $target = $validated['target'];
        if (str_contains($target, ':')) {
            // Only a running container that targets() lists (Index::connectToContainer() picks from that list).
            $server = ListTerminalTargets::servers()->first(fn (Server $server): bool => (string) $server->uuid === str($target)->before(':')->value());
            try {
                $listed = $server instanceof Server && ListTerminalTargets::containers([$server])->contains('uuid', $target);
            } catch (\Exception) {
                $listed = false;
            }
            if (! $listed) {
                return response()->json(['token' => null, 'error' => 'The container is not running.', 'target' => false, 'mode' => null, 'hasShell' => null, 'attachAvailable' => null]);
            }

            return ContainerTerminalController::issue($request, true, str($target)->after(':')->value(), str($target)->before(':')->value(), $validated['mode'] ?? null);
        }

        return ContainerTerminalController::issue($request, false, $target, $target, null);
    }

    /**
     * @param  iterable<int, Server>  $servers
     * @return list<array{uuid: string, name: string}>
     */
    private function serverOptions(iterable $servers): array
    {
        return collect($servers)->map(fn (Server $server): array => ['uuid' => (string) $server->uuid, 'name' => (string) $server->name])->values()->all();
    }
}
