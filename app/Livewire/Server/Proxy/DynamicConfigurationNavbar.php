<?php

namespace App\Livewire\Server\Proxy;

use App\Actions\Proxy\DeleteDynamicConfiguration;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class DynamicConfigurationNavbar extends Component
{
    use AuthorizesRequests;

    public $server_id;

    public Server $server;

    public $fileName = '';

    public $value = '';

    public $newFile = false;

    public function delete(string $fileName)
    {
        try {
            $this->authorize('update', $this->server);
            DeleteDynamicConfiguration::run($this->server, $fileName);
            $this->dispatch('success', 'File deleted.');
            $this->dispatch('loadDynamicConfigurations');
            $this->dispatch('refresh');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.server.proxy.dynamic-configuration-navbar');
    }
}
