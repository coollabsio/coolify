<?php

namespace App\Livewire\Destination\New;

use App\Actions\Destination\CreateDockerDestination;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Docker extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public $servers;

    #[Locked]
    public Server $selectedServer;

    #[Validate(CreateDockerDestination::NAME_RULES)]
    public string $name;

    #[Validate(CreateDockerDestination::NETWORK_RULES)]
    public string $network;

    #[Validate(['required', 'string'])]
    public string $serverId;

    public function mount(?string $server_id = null): void
    {
        $this->network = new_public_id();
        $this->servers = Server::isUsable()->get();

        if (filled($server_id)) {
            $this->selectedServer = Server::ownedByCurrentTeam()->whereKey($server_id)->firstOrFail();

            if (! $this->servers->contains('id', $this->selectedServer->id)) {
                $this->servers->push($this->selectedServer);
            }

            $this->serverId = (string) $this->selectedServer->id;
        } else {
            $foundServer = $this->servers->first();
            if (! $foundServer) {
                throw new \Exception('Server not found.');
            }
            $this->selectedServer = $foundServer;
            $this->serverId = (string) $this->selectedServer->id;
        }
        $this->generateName();
    }

    public function updatedServerId(): void
    {
        $server = $this->servers->find($this->serverId);
        if (! $server) {
            $this->serverId = (string) $this->selectedServer->id;
            $this->dispatch('error', 'Server not found.');

            return;
        }
        $this->selectedServer = $server;
        $this->generateName();
    }

    public function generateName(): void
    {
        $this->name = CreateDockerDestination::defaultName($this->selectedServer, $this->network);
    }

    public function submit(): mixed
    {
        try {
            $this->authorize('update', $this->selectedServer);
            $this->validate();
            $docker = CreateDockerDestination::run($this->selectedServer, $this->name, $this->network);

            return redirectRoute($this, 'destination.show', [$docker->uuid]);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}
