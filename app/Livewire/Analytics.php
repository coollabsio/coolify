<?php

namespace App\Livewire;

use App\Actions\Traffic\LoadTrafficAnalytics;
use App\Livewire\Concerns\BuildsTrafficChartPayload;
use App\Models\Server;
use App\Services\SentinelTrafficClient;
use Illuminate\Contracts\View\View;
use Illuminate\Support\Collection;
use Livewire\Attributes\Lazy;
use Livewire\Attributes\Locked;
use Livewire\Attributes\On;
use Livewire\Attributes\Url;
use Livewire\Component;

#[Lazy]
class Analytics extends Component
{
    use BuildsTrafficChartPayload;

    #[Locked]
    public string $chartId = 'global-analytics';

    #[Locked]
    public ?string $scopedServerUuid = null;

    /** Traffic-enabled servers owned by the current team. */
    public Collection $servers;

    /** @var array<string, string> uuid => name, for the server filter */
    public array $serverOptions = [];

    /** @var array<string, string> uuid => name, for the application/service filter (scoped to the selected server) */
    public array $appOptions = [];

    /**
     * Listbox options for the application/service filter, grouped under project headers so
     * it's clear which resource belongs to which project. Services carry a "(Service)" suffix.
     *
     * @var array<int, array{value: string, label: string, header?: bool}>
     */
    public array $appGroupedOptions = [];

    #[Url(as: 'range')]
    public string $range = '24h';

    #[Url(as: 'server')]
    public string $serverUuid = '';

    #[Url(as: 'app')]
    public string $appUuid = '';

    // Realtime refresh every 60s (the Sentinel cache TTL); off by default, works with every range.
    public bool $live = false;

    public ?array $overview = null;

    public bool $latencyApproximate = false;

    public bool $uniquesApproximate = false;

    /** @var array<int, array<string, mixed>> */
    public array $topApps = [];

    /** @var array<int, array<string, mixed>> */
    public array $topHosts = [];

    /** @var array<int, array<string, mixed>> */
    public array $topPaths = [];

    /** @var array<string, array<int, array<string, mixed>>> */
    public array $breakdowns = [];

    public ?string $attribution = null;

    /** Effective TrafficIpMode of the queried servers; decides how the IP breakdown renders. */
    #[Locked]
    public string $ipMode = 'full';

    /**
     * Per-bucket status-class time series for the stacked area chart, summed across
     * target servers and sorted by bucket.
     *
     * @var array<int, array{bucket: int, s2xx: int, s3xx: int, s4xx: int, s5xx: int}>
     */
    public array $series = [];

    /**
     * Servers that could run traffic analytics but have it off — drives the nudge banner.
     *
     * @var array<int, array{uuid: string, name: string}>
     */
    public array $eligibleDisabledServers = [];

    public string $nudgeKey = '';

    /** Loads the filters and the traffic; one instance per request (it caches the team resources). */
    protected ?LoadTrafficAnalytics $traffic = null;

    public function mount(?string $scopedServerUuid = null): void
    {
        $this->scopedServerUuid = $scopedServerUuid;

        $scope = $this->traffic()->scope($this->scopedServerUuid, $this->serverUuid);
        $this->servers = $scope['servers'];
        $this->serverOptions = $scope['serverOptions'];
        $this->eligibleDisabledServers = $scope['eligibleDisabledServers'];
        $this->nudgeKey = $scope['nudgeKey'];
        $this->serverUuid = $scope['serverUuid'];
        if ($this->scopedServerUuid !== null) {
            $this->chartId = 'server-analytics-'.$this->serverUuid;
        }

        $this->refreshAppOptions();

        if ($this->appUuid !== '' && ! array_key_exists($this->appUuid, $this->appOptions)) {
            $this->appUuid = '';
        }

        if ($this->servers->isNotEmpty()) {
            $this->loadData();
        }
    }

    public function setRange(string $range): void
    {
        $this->range = in_array($range, ['24h', '7d', '30d'], true) ? $range : '24h';
        $this->loadData();
    }

    public function updatedLive(): void
    {
        if ($this->live) {
            $this->loadData();
        }
    }

    #[On('trafficAnalyticsStateChanged')]
    public function refreshTrafficAnalyticsState(): void
    {
        if ($this->scopedServerUuid === null) {
            return;
        }

        $server = Server::ownedByCurrentTeam()->whereUuid($this->scopedServerUuid)->firstOrFail();
        $this->overview = null;
        $this->servers = $server->isTrafficAnalyticsEnabled() ? collect([$server]) : collect();

        if ($this->servers->isNotEmpty()) {
            $this->refreshAppOptions();
            $this->loadData();
        }
    }

    public function updatedServerUuid(): void
    {
        // Scope the app options to the newly selected server and drop an app filter
        // that no longer belongs to it.
        $this->refreshAppOptions();

        if ($this->appUuid !== '' && ! array_key_exists($this->appUuid, $this->appOptions)) {
            $this->appUuid = '';
        }

        $this->loadData();
    }

    public function updatedAppUuid(): void
    {
        $this->loadData();
    }

    protected function refreshAppOptions(): void
    {
        $options = $this->traffic()->appOptions($this->servers, $this->serverUuid);
        $this->appOptions = $options['appOptions'];
        $this->appGroupedOptions = $options['appGroupedOptions'];
    }

    protected function traffic(): LoadTrafficAnalytics
    {
        return $this->traffic ??= LoadTrafficAnalytics::make();
    }

    public function loadData(): void
    {
        $this->resetData();

        $result = $this->traffic()->handle($this->servers, $this->scopedServerUuid, $this->serverUuid, $this->appUuid, $this->range,
            fn (Server $server): SentinelTrafficClient => $this->trafficClient($server));
        if ($result === null) {
            return;
        }
        $this->ipMode = $result['ipMode'];

        if ($result['data'] === null) {
            // The chart lives under wire:ignore, so it only updates via this event — dispatch
            // even when cleared so a previously-populated chart flips to its no-data state
            // instead of keeping stale data.
            $this->dispatch("refreshChartData-{$this->chartId}-status", $this->chartPayload());

            return;
        }

        foreach ($result['data'] as $property => $value) {
            $this->{$property} = $value;
        }

        $this->dispatch("refreshChartData-{$this->chartId}-status", $this->chartPayload());
    }

    /**
     * Payload for the status chart: the stacked-area time series and the KPI sparklines.
     *
     * @return array<string, mixed>
     */
    protected function chartPayload(): array
    {
        return $this->traffic()->chartPayload($this->series, $this->breakdowns, $this->range);
    }

    protected function resetData(): void
    {
        $this->overview = null;
        $this->latencyApproximate = false;
        $this->uniquesApproximate = false;
        $this->topApps = [];
        $this->topHosts = [];
        $this->topPaths = [];
        $this->breakdowns = [];
        $this->attribution = null;
        $this->series = [];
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

    public function placeholder(array $params = []): View
    {
        $scopedServerUuid = $params['scopedServerUuid'] ?? null;
        $hideSkeleton = false;

        if (is_string($scopedServerUuid)) {
            $server = Server::ownedByCurrentTeamCached()->firstWhere('uuid', $scopedServerUuid);
            $hideSkeleton = $server !== null && ! $server->isTrafficAnalyticsEnabled();
        }

        // Rendered instantly; the Sentinel round-trips run in the deferred lazy-load request.
        return view('livewire.analytics-placeholder', compact('hideSkeleton'));
    }

    public function render()
    {
        return view('livewire.analytics');
    }
}
