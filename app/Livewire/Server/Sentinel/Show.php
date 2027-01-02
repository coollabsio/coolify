<?php

namespace App\Livewire\Server\Sentinel;

use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\View\View;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;

    public ?Server $server = null;

    public array $parameters = [];

    public function mount(string $server_uuid): void
    {
        $this->parameters = get_route_parameters();
        try {
            $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        } catch (\Throwable $e) {
            handleError($e, $this);

            return;
        }

        $this->authorize('viewSentinel', $this->server);
    }

    public function render(): View
    {
        return view('livewire.server.sentinel.show');
    }
}
