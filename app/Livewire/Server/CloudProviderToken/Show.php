<?php

namespace App\Livewire\Server\CloudProviderToken;

use App\Actions\Server\AssignServerCloudProviderToken;
use App\Models\CloudProviderToken;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;

    public Server $server;

    public $cloudProviderTokens = [];

    public $parameters = [];

    public string $provider = 'hetzner';

    public string $providerName = 'Hetzner';

    public function mount(string $server_uuid)
    {
        try {
            $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
            $this->loadTokens();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function getListeners()
    {
        return [
            'tokenAdded.hetzner' => 'handleTokenAdded',
            'tokenAdded.digitalocean' => 'handleTokenAdded',
            'tokenAdded.hostinger' => 'handleTokenAdded',
        ];
    }

    public function loadTokens()
    {
        ['provider' => $this->provider, 'providerName' => $this->providerName] = AssignServerCloudProviderToken::providerOf($this->server);

        $this->cloudProviderTokens = CloudProviderToken::where('team_id', $this->server->team_id)
            ->where('provider', $this->provider)
            ->get();
    }

    public function handleTokenAdded($tokenId)
    {
        $this->loadTokens();
    }

    public function setCloudProviderToken($tokenId)
    {
        $ownedToken = CloudProviderToken::where('team_id', $this->server->team_id)->find(filter_var($tokenId, FILTER_VALIDATE_INT, FILTER_NULL_ON_FAILURE));
        if (is_null($ownedToken)) {
            $this->dispatch('error', 'You are not allowed to use this token.');

            return;
        }
        try {
            $this->authorize('update', $this->server);

            $error = AssignServerCloudProviderToken::run($this->server, $ownedToken);
            if ($error !== null) {
                $this->dispatch('error', $error);

                return;
            }

            $this->dispatch('success', "{$this->providerName} token updated successfully.");
            $this->dispatch('refreshServerShow');
        } catch (\Exception $e) {
            $this->server->refresh();
            $this->dispatch('error', $e->getMessage());
        }
    }

    public function validateToken()
    {
        try {
            $this->authorize('update', $this->server);
            $result = AssignServerCloudProviderToken::validateCurrent($this->server, $this->providerName);
            $this->dispatch($result['type'], $result['message']);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.server.cloud-provider-token.show');
    }
}
