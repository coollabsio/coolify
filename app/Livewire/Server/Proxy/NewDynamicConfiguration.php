<?php

namespace App\Livewire\Server\Proxy;

use App\Actions\Proxy\SaveDynamicConfiguration;
use App\Models\Server;
use App\Rules\ValidProxyConfigFilename;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;

class NewDynamicConfiguration extends Component
{
    use AuthorizesRequests;

    public string $fileName = '';

    public string $value = '';

    public bool $newFile = true;

    public ?Server $server = null;

    #[Locked]
    public $server_id;

    #[Locked]
    public $parameters = [];

    public function mount()
    {
        $this->server = Server::ownedByCurrentTeam()->whereId($this->server_id)->first();
        if (is_null($this->server)) {
            $this->redirectRoute('server.index');

            return;
        }
        $this->parameters = get_route_parameters();
        if ($this->fileName !== '') {
            $this->fileName = str_replace('|', '.', $this->fileName);
        }
    }

    public function addDynamicConfiguration()
    {
        try {
            if (is_null($this->server)) {
                return redirect()->route('server.index');
            }
            $this->authorize('update', $this->server);
            $this->validate([
                'fileName' => ['required', new ValidProxyConfigFilename],
                'value' => 'required',
            ]);

            validateFilenameSafe($this->fileName, 'proxy configuration filename');
            // The input shows the name with the extension, also when the save fails.
            $this->fileName = SaveDynamicConfiguration::normalizeFileName($this->server, $this->fileName);
            ['value' => $this->value] = SaveDynamicConfiguration::run($this->server, $this->fileName, $this->value, $this->newFile);
            $this->dispatch('close-modal');
            $this->dispatch('loadDynamicConfigurations');
            $this->dispatch('dynamic-configuration-added');
            $this->dispatch('success', 'Dynamic configuration saved.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.server.proxy.new-dynamic-configuration');
    }
}
