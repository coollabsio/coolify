<?php

namespace App\Livewire\Server;

use App\Actions\Server\LoadDockerCleanupStatus;
use App\Actions\Server\StartDockerCleanup;
use App\Actions\Server\UpdateDockerCleanupSettings;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Computed;
use Livewire\Attributes\Validate;
use Livewire\Component;

class DockerCleanup extends Component
{
    use AuthorizesRequests;

    public Server $server;

    public array $parameters = [];

    #[Validate(['string', 'required'])]
    public string $dockerCleanupFrequency = '*/10 * * * *';

    #[Validate(['integer', 'min:1', 'max:99'])]
    public int $dockerCleanupThreshold = 10;

    #[Validate('boolean')]
    public bool $forceDockerCleanup = false;

    #[Validate('boolean')]
    public bool $deleteUnusedVolumes = false;

    #[Validate('boolean')]
    public bool $deleteUnusedNetworks = false;

    #[Validate('boolean')]
    public bool $disableApplicationImageRetention = false;

    #[Computed]
    public function isCleanupStale(): bool
    {
        return LoadDockerCleanupStatus::isCleanupStale($this->server);
    }

    #[Computed]
    public function lastExecutionTime(): ?string
    {
        return LoadDockerCleanupStatus::lastExecutionTime($this->server);
    }

    #[Computed]
    public function isSchedulerHealthy(): bool
    {
        return LoadDockerCleanupStatus::isSchedulerHealthy();
    }

    public function mount(string $server_uuid)
    {
        try {
            $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
            $this->parameters = get_route_parameters();
            $this->syncData();
        } catch (\Throwable) {
            return redirect()->route('server.index');
        }
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            $this->validate();
            try {
                UpdateDockerCleanupSettings::run($this->server, [
                    'dockerCleanupFrequency' => $this->dockerCleanupFrequency,
                    'dockerCleanupThreshold' => $this->dockerCleanupThreshold,
                    'forceDockerCleanup' => $this->forceDockerCleanup,
                    'deleteUnusedVolumes' => $this->deleteUnusedVolumes,
                    'deleteUnusedNetworks' => $this->deleteUnusedNetworks,
                    'disableApplicationImageRetention' => $this->disableApplicationImageRetention,
                ]);
            } catch (\InvalidArgumentException $e) {
                $this->dockerCleanupFrequency = $this->server->settings->getOriginal('docker_cleanup_frequency');
                throw new \Exception($e->getMessage());
            }
        } else {
            $this->forceDockerCleanup = $this->server->settings->force_docker_cleanup;
            $this->dockerCleanupFrequency = $this->server->settings->docker_cleanup_frequency;
            $this->dockerCleanupThreshold = $this->server->settings->docker_cleanup_threshold;
            $this->deleteUnusedVolumes = $this->server->settings->delete_unused_volumes;
            $this->deleteUnusedNetworks = $this->server->settings->delete_unused_networks;
            $this->disableApplicationImageRetention = $this->server->settings->disable_application_image_retention;
        }
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->server);
            $this->syncData(true);
            $this->dispatch('success', 'Server updated.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function manualCleanup()
    {
        try {
            $this->authorize('update', $this->server);
            StartDockerCleanup::run($this->server, $this->deleteUnusedVolumes, $this->deleteUnusedNetworks);
            $this->dispatch('success', StartDockerCleanup::STARTED_MESSAGE);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->server);
            $this->syncData(true);
            $this->dispatch('success', 'Server updated.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.server.docker-cleanup');
    }
}
