<?php

namespace App\Livewire\Server\Proxy;

use App\Actions\Proxy\ListDynamicConfigurations;
use App\Models\Server;
use App\Traits\ListensToTeamChannel;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Component;

class DynamicConfigurations extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;

    public const MAX_CONFIGURATION_FILE_SIZE_BYTES = ListDynamicConfigurations::MAX_CONFIGURATION_FILE_SIZE_BYTES;

    public const MAX_TOTAL_CONFIGURATION_SIZE_BYTES = ListDynamicConfigurations::MAX_TOTAL_CONFIGURATION_SIZE_BYTES;

    public const MAX_CONFIGURATION_FILES = ListDynamicConfigurations::MAX_CONFIGURATION_FILES;

    public ?Server $server = null;

    public $parameters = [];

    public Collection $contents;

    public function getListeners()
    {
        return [
            'loadDynamicConfigurations',
            ...$this->teamChannelListeners([
                'ProxyStatusChangedUI' => 'loadDynamicConfigurations',
            ]),
        ];
    }

    protected $rules = [
        'contents.*' => 'nullable|string',
    ];

    public function initLoadDynamicConfigurations()
    {
        $this->loadDynamicConfigurations();
    }

    public function loadDynamicConfigurations()
    {
        try {
            $this->authorize('view', $this->server);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
        // Only a validated server: this logs in over SSH outside the validation limit.
        if (! $this->server->isFunctional()) {
            return;
        }
        $canUpdate = (bool) auth()->user()?->can('update', $this->server);
        ['contents' => $contents, 'skipped' => $skippedFiles] = ListDynamicConfigurations::run($this->server, $canUpdate);
        if (! $canUpdate) {
            // Members see file names only; contents can hold credentials.
            $this->contents = $contents;
            $this->dispatch('$refresh');

            return;
        }
        if ($skippedFiles->isNotEmpty()) {
            $this->dispatch('warning', 'Some dynamic configurations were not loaded because they exceed the safe display limits: '.$skippedFiles->implode(', '));
        }
        $this->contents = $contents;
        $this->dispatch('$refresh');
        $this->dispatch('success', 'Dynamic configurations loaded.');
    }

    public function mount(string $server_uuid)
    {
        $this->parameters = get_route_parameters();
        try {
            $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->first();
            if (is_null($this->server)) {
                return redirect()->route('server.index');
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.server.proxy.dynamic-configurations');
    }
}
