<?php

namespace App\Livewire\Terminal;

use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\On;
use Livewire\Component;

class Index extends Component
{
    use AuthorizesRequests;

    public $selected_uuid = 'default';

    public $servers = [];

    public $containers = [];

    public bool $isLoadingContainers = true;

    public function mount()
    {
        $this->authorize('canAccessTerminal');
        $this->servers = Server::isReachable()->get()->filter(function ($server) {
            return $server->isTerminalEnabled();
        });
    }

    /**
     * The server list comes from the snapshot of the page. Each update needs admin in the team of every listed server,
     * as the terminal of a resource does, also after a demotion or a switch of the session team.
     */
    public function hydrate(): void
    {
        $user = auth()->user();
        $isAdminOfEveryServer = collect($this->servers)->every(fn (Server $server) => $user->isAdminOfTeam((int) $server->team_id));

        abort_unless($isAdminOfEveryServer, 403, 'Access to terminal functionality is restricted to team administrators');
    }

    public function loadContainers()
    {
        try {
            $this->authorize('canAccessTerminal');
            $this->containers = $this->getAllActiveContainers();
        } catch (\Exception $e) {
            return handleError($e, $this);
        } finally {
            $this->isLoadingContainers = false;
        }
    }

    private function getAllActiveContainers()
    {
        return collect($this->servers)->flatMap(function ($server) {
            if (! $server->isFunctional()) {
                return [];
            }

            return $server->loadAllContainers()->map(function ($container) use ($server) {
                $state = data_get_str($container, 'State')->lower();
                if ($state->contains('running')) {
                    return [
                        'name' => data_get($container, 'Names'),
                        'connection_name' => data_get($container, 'Names'),
                        'uuid' => $server->uuid.':'.data_get($container, 'Names'),
                        'status' => data_get_str($container, 'State')->lower(),
                        'server' => $server,
                        'server_uuid' => $server->uuid,
                    ];
                }

                return null;
            })->filter();
        })->sortBy('name');
    }

    public function updatedSelectedUuid()
    {
        if ($this->selected_uuid === 'default') {
            // When cleared to default, do nothing (no error message)
            return;
        }
        $this->connectToContainer();
    }

    #[On('connectToContainer')]
    public function connectToContainer()
    {
        $this->authorize('canAccessTerminal');
        if ($this->selected_uuid === 'default') {
            $this->dispatch('error', 'Please select a server or a container.');

            return;
        }
        $container = collect($this->containers)->firstWhere('uuid', $this->selected_uuid);
        $this->dispatch('send-terminal-command',
            isset($container),
            $container['connection_name'] ?? $this->selected_uuid,
            $container['server_uuid'] ?? $this->selected_uuid
        );
    }

    public function render()
    {
        return view('livewire.terminal.index');
    }
}
