<?php

namespace App\Livewire\Project\Shared;

use App\Actions\Terminal\IssueTerminalSession;
use App\Actions\Terminal\ListTerminalContainers;
use App\Models\Application;
use App\Models\Node;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Server;
use App\Models\Service;
use App\Support\ValidationPatterns;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Attributes\On;
use Livewire\Component;

class ExecuteContainerCommand extends Component
{
    use AuthorizesRequests;

    public $selected_container = 'default';

    #[Locked]
    public Collection $containers;

    public $parameters;

    public $resource;

    public string $type;

    public Collection $servers;

    public bool $isConnecting = false;

    public bool $containersLoaded = false;

    /**
     * Container picker entries. Alpine reads them through entangle, because containers load after the first render.
     *
     * @var list<array{value: string, label: string}>
     */
    public array $containerOptions = [];

    protected $rules = [
        'server' => 'required',
        'container' => 'required',
        'command' => 'required',
    ];

    public function mount(): void
    {
        $this->parameters = get_route_parameters();
        $this->containers = collect();
        $this->servers = collect();
        if (data_get($this->parameters, 'application_uuid')) {
            $this->type = 'application';
            $this->resource = Application::ownedByCurrentTeam()->where('uuid', $this->parameters['application_uuid'])->firstOrFail();
            $this->authorize('view', $this->resource);
            if ($this->resource->destination->server->isFunctional()) {
                $this->servers = $this->servers->push($this->resource->destination->server);
            }
            foreach ($this->resource->additional_servers as $server) {
                if ($server->isFunctional()) {
                    $this->servers = $this->servers->push($server);
                }
            }
        } elseif (data_get($this->parameters, 'database_uuid')) {
            $this->type = 'database';
            $resource = getResourceByUuid($this->parameters['database_uuid'], data_get(auth()->user()->currentTeam(), 'id'));
            if (is_null($resource)) {
                abort(404);
            }
            $this->resource = $resource;
            $this->authorize('view', $this->resource);
            if ($this->resource->destination->server->isFunctional()) {
                $this->servers = $this->servers->push($this->resource->destination->server);
            }
        } elseif (data_get($this->parameters, 'service_uuid')) {
            $this->type = 'service';
            $this->resource = Service::ownedByCurrentTeam()->where('uuid', $this->parameters['service_uuid'])->firstOrFail();
            $this->authorize('view', $this->resource);
            if ($this->resource->server->isFunctional()) {
                $this->servers = $this->servers->push($this->resource->server);
            }
        } elseif (data_get($this->parameters, 'server_uuid')) {
            $this->type = 'server';
            $this->resource = Server::ownedByCurrentTeam()->where('uuid', $this->parameters['server_uuid'])->firstOrFail();
            $this->authorize('view', $this->resource);
            $this->servers = $this->servers->push($this->resource);
            $this->containersLoaded = true;
        } elseif (data_get($this->parameters, 'workload_uuid')) {
            abort_unless(nodesEnabled(), 404);
            $this->type = 'cluster';
            $this->resource = NodeWorkload::query()
                ->where('uuid', $this->parameters['workload_uuid'])
                ->where('team_id', currentTeam()->id)
                ->firstOrFail();
            $this->authorize('view', $this->resource);
        } elseif (data_get($this->parameters, 'stack_uuid')) {
            abort_unless(nodesEnabled(), 404);
            $this->type = 'stack';
            $this->resource = NodeStack::query()
                ->where('uuid', $this->parameters['stack_uuid'])
                ->where('team_id', currentTeam()->id)
                ->firstOrFail();
            $this->authorize('view', $this->resource);
        } elseif (data_get($this->parameters, 'node_uuid')) {
            abort_unless(nodesEnabled(), 404);
            $this->type = 'node';
            $this->resource = Node::query()
                ->where('uuid', $this->parameters['node_uuid'])
                ->where('team_id', currentTeam()->id)
                ->firstOrFail();
            $this->authorize('view', $this->resource);
            $this->servers = $this->servers->push($this->resource);
            $this->containersLoaded = true;
        }
        if ($this->type !== 'node') {
            $this->servers = $this->servers->sortByDesc(fn ($server) => $server->isTerminalEnabled());
        }
    }

    /**
     * Livewire restores the resource from the snapshot without the route middleware. Check again that the user
     * can view it and is an admin of its team, not of the session team.
     */
    private function authorizeTerminalOfResource(): void
    {
        $this->authorize('view', $this->resource);
        // team() of a cluster stack is a relation, so read the column.
        $teamId = $this->resource instanceof Server || $this->resource instanceof Node || $this->resource instanceof NodeStack || $this->resource instanceof NodeWorkload
            ? $this->resource->team_id
            : $this->resource->team()?->id;
        abort_unless(! is_null($teamId) && auth()->user()->isAdminOfTeam((int) $teamId), 403, 'Access to terminal functionality is restricted to team administrators');
    }

    public function loadContainers(): void
    {
        $this->authorizeTerminalOfResource();

        if ($this->containersLoaded) {
            return;
        }

        $this->containers = ListTerminalContainers::run($this->resource, $this->servers);
        $this->containerOptions = $this->containers->map(fn (array $container) => [
            'value' => $this->containerTarget($container),
            'label' => (data_get($container, 'service') ?? data_get($container, 'container.Names')).' · '.data_get($container, 'server.name'),
        ])->values()->all();

        if ($this->containers->count() === 1) {
            $this->selected_container = $this->containerTarget($this->containers->first());
            $this->connectToContainer();
        } elseif ($this->containers->count() > 1) {
            // The terminal was rendered with auto-start before the containers were known.
            $this->dispatch(Terminal::AUTO_START_CANCELLED_EVENT)->to(Terminal::class);
        }

        $this->containersLoaded = true;
    }

    private function containerTarget(array $container): string
    {
        return ListTerminalContainers::target($container);
    }

    public function updatedSelectedContainer()
    {
        if ($this->selected_container !== 'default') {
            $this->connectToContainer();
        }
    }

    #[On('connectToServer')]
    public function connectToServer()
    {
        try {
            $this->authorize('canAccessTerminal');
            $server = $this->servers->first();
            $this->authorize('view', $server);
            if ($server instanceof Server && $server->isForceDisabled()) {
                throw new \RuntimeException('Server is disabled.');
            }
            if ($server instanceof Node && (! $server->is_reachable || ! $server->is_usable)) {
                throw new \RuntimeException('Server is not ready.');
            }
            $this->dispatch(
                'send-terminal-command',
                false,
                data_get($server, 'name'),
                data_get($server, 'uuid'),
                null,
                $server instanceof Node ? 'node' : 'server',
            );

            // Dispatch a frontend event to ensure terminal gets focus after connection
            $this->dispatch('terminal-should-focus');
        } catch (\Throwable $e) {
            $this->failTerminalSession(IssueTerminalSession::sessionFailureMessage($e));
        } finally {
            $this->isConnecting = false;
        }
    }

    #[On('connectToContainer')]
    public function connectToContainer()
    {
        if ($this->selected_container === 'default') {
            $this->failTerminalSession('Please select a container.');

            return;
        }
        try {
            $this->authorize('canAccessTerminal');
            // Validate container name format
            if (! ValidationPatterns::isValidContainerName(str($this->selected_container)->after(':')->value())) {
                throw new \InvalidArgumentException('Invalid container name format');
            }

            // Verify container exists in our allowed list
            $container = $this->containers->first(fn ($candidate) => $this->containerTarget($candidate) === $this->selected_container);
            if (is_null($container)) {
                throw new \RuntimeException('Container not found.');
            }

            if (in_array($this->type, ['cluster', 'stack'], true)) {
                $this->connectToClusterContainer($container);

                return;
            }

            // Verify server ownership and status
            $server = data_get($container, 'server');
            if (! $server || ! $server instanceof Server) {
                throw new \RuntimeException('Invalid server configuration.');
            }

            $this->authorize('view', $server);

            if ($server->isForceDisabled()) {
                throw new \RuntimeException('Server is disabled.');
            }

            // Additional ownership verification based on resource type
            $resourceServer = match ($this->type) {
                'application' => $this->resource->destination->server,
                'database' => $this->resource->destination->server,
                'service' => $this->resource->server,
                default => throw new \RuntimeException('Invalid resource type.')
            };

            if ($server->id !== $resourceServer->id && ! $this->resource->additional_servers->contains('id', $server->id)) {
                throw new \RuntimeException('Server ownership verification failed.');
            }

            $this->dispatch(
                'send-terminal-command',
                true,
                data_get($container, 'container.Names'),
                data_get($container, 'server.uuid')
            );

            // Dispatch a frontend event to ensure terminal gets focus after connection
            $this->dispatch('terminal-should-focus');
        } catch (\Throwable $e) {
            $this->failTerminalSession(IssueTerminalSession::sessionFailureMessage($e));
        } finally {
            $this->isConnecting = false;
        }
    }

    /**
     * A cluster application container runs on a Node. The terminal opens it through Flux, which only reaches
     * workload containers (decision 0018).
     *
     * @param  array{server: Node, container: array{Names: string}, workload_uuid: string, service: ?string}  $container
     */
    private function connectToClusterContainer(array $container): void
    {
        $node = $container['server'];
        $workload = $this->type === 'stack'
            ? $this->resource->workloads()->where('uuid', $container['workload_uuid'])->firstOrFail()
            : $this->resource;
        $this->authorize('update', $workload);
        if (! $workload->nodes()->whereKey($node->id)->exists()) {
            throw new \RuntimeException('Server ownership verification failed.');
        }

        $this->dispatch('send-terminal-command', true, $container['container']['Names'], $node->uuid, null, 'node');
        $this->dispatch('terminal-should-focus');
    }

    /**
     * Stop the terminal "connecting…" state and show why. The terminal also shows the toast.
     */
    private function failTerminalSession(string $message): void
    {
        $this->dispatch(Terminal::SESSION_FAILED_EVENT, message: $message)->to(Terminal::class);
    }

    public function render()
    {
        return view('livewire.project.shared.execute-container-command');
    }
}
