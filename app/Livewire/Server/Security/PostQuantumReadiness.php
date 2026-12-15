<?php

namespace App\Livewire\Server\Security;

use App\Models\Server;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class PostQuantumReadiness extends Component
{
    use AuthorizesRequests;

    public Server $server;

    public function mount(string $server_uuid)
    {
        try {
            $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
            $this->authorize('update', $this->server);
        } catch (\Throwable) {
            return redirect()->route('server.index');
        }
    }

    public function checkWhenUnknown(): void
    {
        if (! array_key_exists('ssh_server_software', $this->server->server_metadata ?? []) && $this->server->isFunctional()) {
            $this->authorize('update', $this->server);
            $this->server->gatherServerMetadata();
            $this->server->refresh();
        }
    }

    public function check(): void
    {
        try {
            $this->authorize('update', $this->server);
            Server::throttleValidation($this->server->team_id, $this->server->ip);
            $this->server->gatherServerMetadata()
                ? $this->dispatch('success', 'SSH checked.')
                : $this->dispatch('error', 'Could not connect to the server.');
            $this->server->refresh();
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function render(): View
    {
        return view('livewire.server.security.post-quantum-readiness', [
            'software' => data_get($this->server->server_metadata, 'ssh_server_software'),
            'keyExchange' => data_get($this->server->server_metadata, 'ssh_key_exchange'),
            'hostKey' => strtok((string) $this->server->settings->ssh_host_key, ' ') ?: null,
            'privateKey' => $this->server->privateKey,
        ]);
    }
}
