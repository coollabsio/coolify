<?php

namespace App\Livewire\Server;

use App\Actions\Server\UpdateTrafficAnalyticsSettings;
use App\Livewire\Analytics;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\View\View;
use Livewire\Attributes\Validate;
use Livewire\Component;

class TrafficAnalyticsSettings extends Component
{
    use AuthorizesRequests;

    public Server $server;

    public bool $isTrafficAnalyticsEnabled;

    #[Validate(['required', 'integer', 'min:1', 'max:1000'])]
    public int|string $trafficTopn;

    #[Validate(['required', 'integer', 'min:0'])]
    public int|string $trafficSampleThreshold;

    #[Validate(['required', 'integer', 'min:1', 'max:365'])]
    public int|string $trafficRetention1hDays;

    #[Validate(['required', 'integer', 'min:1', 'max:3650'])]
    public int|string $trafficRetention1dDays;

    public bool $isGeoipEnabled;

    #[Validate(['required', 'integer', 'min:1'])]
    public int|string $geoipRefreshDays;

    #[Validate(['nullable', 'string', 'max:255'])]
    public ?string $geoipMaxmindLicenseKey = null;

    #[Validate(['required', 'string', 'in:full,anonymized,off'])]
    public string $trafficIpMode = 'full';

    public function mount(): void
    {
        $this->authorize('update', $this->server);
        $this->syncData();
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            $this->validate();
            UpdateTrafficAnalyticsSettings::run($this->server, [
                'trafficTopn' => $this->trafficTopn,
                'trafficSampleThreshold' => $this->trafficSampleThreshold,
                'trafficRetention1hDays' => $this->trafficRetention1hDays,
                'trafficRetention1dDays' => $this->trafficRetention1dDays,
                'isGeoipEnabled' => $this->isGeoipEnabled,
                'geoipRefreshDays' => $this->geoipRefreshDays,
                'geoipMaxmindLicenseKey' => $this->geoipMaxmindLicenseKey,
                'trafficIpMode' => $this->trafficIpMode,
            ]);

            return;
        }

        $this->isTrafficAnalyticsEnabled = $this->server->isTrafficAnalyticsEnabled();
        foreach (UpdateTrafficAnalyticsSettings::values($this->server) as $property => $value) {
            $this->{$property} = $value;
        }
    }

    public function toggleTrafficAnalytics(): void
    {
        try {
            $this->authorize('update', $this->server);
            [$type, $message] = UpdateTrafficAnalyticsSettings::make()->toggle($this->server);
            if ($type === 'error') {
                $this->dispatch('error', $message);

                return;
            }

            $this->isTrafficAnalyticsEnabled = $this->server->isTrafficAnalyticsEnabled();
            $this->dispatch('trafficAnalyticsStateChanged')->to(Analytics::class);
            $this->dispatch('success', $message);
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function saveTrafficAnalyticsSettings(): void
    {
        try {
            $this->authorize('update', $this->server);
            $this->syncData(true);
            $this->dispatch('success', 'Traffic analytics settings updated. Restarting Sentinel.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function render(): View
    {
        return view('livewire.server.traffic-analytics-settings', [
            'unsupportedReason' => $this->server->trafficAnalyticsUnsupportedReason(),
            'caddyRedeployNote' => UpdateTrafficAnalyticsSettings::caddyRedeployNote($this->server),
            'outdatedCaddyImage' => $this->server->outdatedCaddyProxyImage(),
        ]);
    }
}
