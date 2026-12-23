<?php

namespace App\Livewire\Server;

use App\Actions\Destination\CreateDockerDestination;
use App\Actions\Server\AddServerNetworkDestination;
use App\Actions\Server\ScanServerNetworks;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Validator;
use Livewire\Component;

class Destinations extends Component
{
    use AuthorizesRequests;

    public Server $server;

    public Collection $networks;

    public function mount(string $server_uuid)
    {
        try {
            $this->networks = collect();
            $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function add($name)
    {
        $this->authorize('update', $this->server);
        if (Validator::make(['network' => $name], ['network' => CreateDockerDestination::NETWORK_RULES])->fails()) {
            $this->dispatch('error', 'Invalid network name.');

            return;
        }
        try {
            AddServerNetworkDestination::run($this->server, $name);
        } catch (\DomainException $e) {
            $this->dispatch('error', $e->getMessage());
        }
    }

    public function scan()
    {
        try {
            $this->authorize('update', $this->server);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
        // A scan logs in over SSH outside the validation limit, so only on a validated server.
        if (! $this->server->isFunctional()) {
            $this->dispatch('error', 'The server is not validated or not reachable. Validate it first.');

            return;
        }
        $this->networks = ScanServerNetworks::run($this->server);
        if ($this->networks->count() === 0) {
            $this->dispatch('success', 'No new destinations found on this server.');

            return;
        }
        $this->dispatch('success', 'Scan done.');
    }

    public function render()
    {
        return view('livewire.server.destinations');
    }
}
