<?php

namespace App\Livewire\Server;

use App\Actions\Server\UpdateServerAdvancedSettings;
use App\Models\Server;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Advanced extends Component
{
    public Server $server;

    public array $parameters = [];

    #[Validate(UpdateServerAdvancedSettings::RULES['serverDiskUsageCheckFrequency'])]
    public string $serverDiskUsageCheckFrequency = '0 23 * * *';

    #[Validate(UpdateServerAdvancedSettings::RULES['serverDiskUsageNotificationThreshold'])]
    public int|string $serverDiskUsageNotificationThreshold = 50;

    #[Validate(UpdateServerAdvancedSettings::RULES['serverDiskUsageNotificationIntervalHours'])]
    public int|string $serverDiskUsageNotificationIntervalHours = 24;

    #[Validate(UpdateServerAdvancedSettings::RULES['concurrentBuilds'])]
    public int|string $concurrentBuilds = 1;

    #[Validate(UpdateServerAdvancedSettings::RULES['dynamicTimeout'])]
    public int|string $dynamicTimeout = 1;

    #[Validate(UpdateServerAdvancedSettings::RULES['deploymentQueueLimit'])]
    public int|string $deploymentQueueLimit = 25;

    #[Validate(UpdateServerAdvancedSettings::RULES['backupCompressionCpuPercentage'])]
    public int|string $backupCompressionCpuPercentage = 25;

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
                UpdateServerAdvancedSettings::run($this->server, [
                    'serverDiskUsageCheckFrequency' => $this->serverDiskUsageCheckFrequency,
                    'serverDiskUsageNotificationThreshold' => $this->serverDiskUsageNotificationThreshold,
                    'serverDiskUsageNotificationIntervalHours' => $this->serverDiskUsageNotificationIntervalHours,
                    'concurrentBuilds' => $this->concurrentBuilds,
                    'dynamicTimeout' => $this->dynamicTimeout,
                    'deploymentQueueLimit' => $this->deploymentQueueLimit,
                    'backupCompressionCpuPercentage' => $this->backupCompressionCpuPercentage,
                ]);
            } catch (\InvalidArgumentException $e) {
                $this->serverDiskUsageCheckFrequency = $this->server->settings->getOriginal('server_disk_usage_check_frequency');

                throw new \Exception($e->getMessage());
            }
        } else {
            $this->concurrentBuilds = $this->server->settings->concurrent_builds;
            $this->dynamicTimeout = $this->server->settings->dynamic_timeout;
            $this->deploymentQueueLimit = $this->server->settings->deployment_queue_limit;
            $this->backupCompressionCpuPercentage = $this->server->settings->backup_compression_cpu_percentage;
            $this->serverDiskUsageNotificationThreshold = $this->server->settings->server_disk_usage_notification_threshold;
            $this->serverDiskUsageCheckFrequency = $this->server->settings->server_disk_usage_check_frequency;
            $this->serverDiskUsageNotificationIntervalHours = $this->server->settings->server_disk_usage_notification_interval_hours;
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
        return view('livewire.server.advanced');
    }
}
