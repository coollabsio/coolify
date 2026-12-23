<?php

namespace App\Livewire\Project\Shared;

use App\Actions\Shared\ResourceServerOperations;
use App\Models\Application;
use App\Traits\ListensToTeamChannel;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Component;

class Destination extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;

    public $resource;

    public Collection $networks;

    public function getListeners()
    {
        return [
            'refresh' => 'mount',
            ...$this->teamChannelListeners([
                'ApplicationStatusChanged' => 'loadData',
                'ServiceStatusChanged' => 'mount',
            ]),
        ];
    }

    public function mount()
    {
        $this->networks = collect([]);
        $this->loadData();
    }

    public function loadData()
    {
        $this->networks = ResourceServerOperations::for($this->resource)->availableNetworks();
    }

    /**
     * Shows a toast [type, title, description?] of ResourceServerOperations.
     *
     * @param  array{0: string, 1: string, 2?: string}  $toast
     */
    private function dispatchToast(array $toast): void
    {
        [$type, $title] = $toast;
        isset($toast[2]) ? $this->dispatch($type, $title, $toast[2]) : $this->dispatch($type, $title);
    }

    public function stop($serverId)
    {
        abort_unless($this->resource instanceof Application, 404);

        try {
            $this->authorize('deploy', $this->resource);
            ResourceServerOperations::for($this->resource)->stop((int) $serverId);
            $this->loadData();
            $this->dispatch('refresh');
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function redeploy(int $network_id, int $server_id)
    {
        abort_unless($this->resource instanceof Application, 404);

        try {
            $this->authorize('deploy', $this->resource);
            $result = ResourceServerOperations::for($this->resource)->redeploy($network_id, $server_id);
            if (isset($result['toast'])) {
                $this->dispatchToast($result['toast']);

                return;
            }

            return redirectRoute($this, 'project.application.deployment.show', [
                'project_uuid' => data_get($this->resource, 'environment.project.uuid'),
                'application_uuid' => data_get($this->resource, 'uuid'),
                'deployment_uuid' => $result['deployment_uuid'],
                'environment_uuid' => data_get($this->resource, 'environment.uuid'),
            ]);
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function promote(int $network_id, int $server_id)
    {
        try {
            $this->authorize('update', $this->resource);
            $error = ResourceServerOperations::for($this->resource)->promote($network_id, $server_id);
            if ($error) {
                $this->dispatchToast($error);

                return;
            }
            $this->loadData();
            $this->dispatch('refresh');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function refreshServers()
    {
        ResourceServerOperations::for($this->resource)->refreshServers();
        $this->loadData();
        $this->dispatch('refresh');
    }

    public function addServer(int $network_id, int $server_id)
    {
        try {
            $this->authorize('update', $this->resource);
            $error = ResourceServerOperations::for($this->resource)->add($network_id, $server_id);
            if ($error) {
                $this->dispatchToast($error);

                return;
            }
            $this->dispatch('refresh');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function removeServer(int $network_id, int $server_id, $password, $selectedActions = [])
    {
        try {
            $this->authorize('update', $this->resource);
            if (! verifyPasswordConfirmation($password, $this)) {
                return 'The provided password is incorrect.';
            }

            $toast = ResourceServerOperations::for($this->resource)->remove($network_id, $server_id);
            if ($toast) {
                $this->dispatchToast($toast);
                if ($toast[0] === 'error') {
                    return;
                }
            }
            $this->loadData();
            $this->dispatch('refresh');

            return true;
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }
}
