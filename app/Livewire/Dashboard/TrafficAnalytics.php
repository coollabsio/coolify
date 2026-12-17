<?php

namespace App\Livewire\Dashboard;

use App\Actions\Dashboard\LoadDashboardTraffic;
use App\Livewire\Concerns\BuildsTrafficChartPayload;
use App\Models\Server;
use App\Services\SentinelTrafficClient;
use Illuminate\Contracts\View\View;
use Illuminate\Support\Collection;
use Livewire\Attributes\Lazy;
use Livewire\Attributes\Locked;
use Livewire\Component;

#[Lazy]
class TrafficAnalytics extends Component
{
    use BuildsTrafficChartPayload;

    #[Locked]
    public string $chartId = 'dashboard-traffic';

    public Collection $servers;

    public string $range = '24h';

    public ?array $overview = null;

    public bool $latencyApproximate = false;

    public bool $uniquesApproximate = false;

    /**
     * Per-bucket status-class series, summed across servers; feeds the KPI sparklines.
     *
     * @var array<int, array{bucket: int, s2xx: int, s3xx: int, s4xx: int, s5xx: int}>
     */
    public array $series = [];

    public function mount(): void
    {
        $this->servers = Server::ownedByCurrentTeamCached()
            ->filter(fn (Server $server) => $server->isTrafficAnalyticsEnabled())
            ->values();

        if ($this->servers->isNotEmpty()) {
            $this->loadData();
        }
    }

    public function setRange(string $range): void
    {
        $this->range = in_array($range, LoadDashboardTraffic::RANGES, true) ? $range : '24h';
        $this->loadData();
    }

    public function loadData(): void
    {
        $this->reset('overview', 'latencyApproximate', 'uniquesApproximate', 'series');

        foreach ($this->servers as $server) {
            $this->authorize('viewTrafficAnalytics', $server);
        }

        if ($this->servers->isEmpty()) {
            return;
        }

        $result = LoadDashboardTraffic::run($this->servers, $this->range, fn (Server $server) => $this->trafficClient($server));
        if ($result['overview'] === null) {
            // Every server's fetch failed; don't present an all-zero KPI panel as if it were real data.
            return;
        }

        $this->overview = $result['overview'];
        $this->latencyApproximate = $result['latencyApproximate'];
        $this->uniquesApproximate = $result['uniquesApproximate'];
        $this->series = $result['series'];

        $this->dispatch("refreshChartData-{$this->chartId}-status", [
            'requestsSpark' => $this->requestsSpark(),
            'sparkCategories' => array_column($this->series, 'bucket'),
            'errorsSpark' => $this->errorsSpark(),
            'bandwidthSpark' => $this->bandwidthSpark(),
            'uniquesSpark' => $this->uniquesSpark(),
        ]);
    }

    public function errorRate(): float
    {
        if (! $this->overview || (int) ($this->overview['requests'] ?? 0) === 0) {
            return 0.0;
        }

        $errors = (int) ($this->overview['s4xx'] ?? 0) + (int) ($this->overview['s5xx'] ?? 0);

        return round(($errors / $this->overview['requests']) * 100, 2);
    }

    public function bandwidthBytes(): int
    {
        if (! $this->overview) {
            return 0;
        }

        return (int) ($this->overview['bytesIn'] ?? 0) + (int) ($this->overview['bytesOut'] ?? 0);
    }

    protected function trafficClient(Server $server): SentinelTrafficClient
    {
        return app(SentinelTrafficClient::class, ['server' => $server]);
    }

    public function placeholder(): View
    {
        // Rendered instantly on the dashboard; Sentinel round-trips run in the deferred request.
        return view('livewire.dashboard.traffic-analytics-placeholder');
    }

    public function render()
    {
        return view('livewire.dashboard.traffic-analytics');
    }
}
