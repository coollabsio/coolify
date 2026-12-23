<?php

namespace App\Livewire\Fleet;

use App\Actions\Fleet\LoadFleetMetrics;
use App\Models\Server;
use App\Services\FleetMetricsAggregator;
use App\Services\SentinelMetricsClient;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\RateLimiter;
use Livewire\Attributes\Lazy;
use Livewire\Attributes\Url;
use Livewire\Component;

#[Lazy]
class Metrics extends Component
{
    use AuthorizesRequests;

    public string $chartId = 'fleet-metrics';

    /** Metrics-enabled servers owned by the current team. */
    public Collection $servers;

    /** @var array<string, string> uuid => name */
    public array $serverOptions = [];

    /** @var array<int, string> Names of the servers where the user can turn metrics on; filled only when no server has metrics. */
    public array $enableableServers = [];

    #[Url(as: 'range')]
    public string $range = '24h';

    #[Url(as: 'server')]
    public string $serverUuid = '';

    #[Url(as: 'cmetric')]
    public string $containerMetric = 'cpu';

    private const CONTAINER_METRICS = LoadFleetMetrics::CONTAINER_METRICS;

    public bool $live = false;

    /** @var array<string, mixed> */
    public array $kpis = [];

    /** @var array<int, array<string, mixed>> */
    public array $serverRows = [];

    /** @var array<int, array<string, mixed>> All fetched containers, kept so the metric toggle re-ranks without re-fetching. */
    public array $containersRaw = [];

    /** @var array<int, array<string, mixed>> */
    public array $topContainers = [];

    /** @var array<string, mixed> Trend series for the charts, also embedded for first paint. */
    public array $chartData = [];

    /** Loads the servers and their metrics; one instance per request (it caches the container names). */
    protected ?LoadFleetMetrics $fleet = null;

    public function mount(): void
    {
        $this->refreshServers();

        $this->normalizeContainerMetric();

        if ($this->servers->isNotEmpty()) {
            $this->loadData();
        }
    }

    public function hydrate(): void
    {
        $previous = array_column($this->serverRows, 'uuid');
        $this->refreshServers();
        $current = $this->targetServers()->pluck('uuid')->all();
        sort($previous);
        sort($current);

        if ($previous !== $current) {
            $this->loadData();
        }
    }

    private function refreshServers(): void
    {
        $scope = $this->fleet()->servers();
        $this->servers = $scope['servers'];
        $this->enableableServers = $scope['enableableServers'];
        $this->serverOptions = $scope['serverOptions'];

        if ($this->serverUuid !== '' && ! array_key_exists($this->serverUuid, $this->serverOptions)) {
            $this->serverUuid = '';
        }
    }

    protected function fleet(): LoadFleetMetrics
    {
        return $this->fleet ??= LoadFleetMetrics::make();
    }

    public function enableMetrics(): void
    {
        try {
            $result = $this->fleet()->enable();
            if ($result === null) {
                return;
            }

            $this->loadData();
            if ($result['enabled'] > 0) {
                $this->dispatch('success', 'Metrics enabled on '.$result['enabled'].' '.str('server')->plural($result['enabled']).'. Sentinel is starting, data shows in about one minute.');
            }
            if ($result['failed'] !== []) {
                $this->dispatch('error', 'Could not enable metrics on '.implode(', ', $result['failed']).'. Check the server settings and try again.');
            }
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function updatedServerUuid(): void
    {
        $this->loadData();
    }

    public function updatedContainerMetric(): void
    {
        $this->normalizeContainerMetric();

        // Re-rank the already-fetched containers; no need to re-hit Sentinel.
        $this->topContainers = FleetMetricsAggregator::rankContainers($this->containersRaw, $this->containerMetric);
    }

    private function normalizeContainerMetric(): void
    {
        if (! in_array($this->containerMetric, self::CONTAINER_METRICS, true)) {
            $this->containerMetric = 'cpu';
        }
    }

    public function setRange(string $range): void
    {
        $this->range = in_array($range, ['24h', '7d', '30d'], true) ? $range : '24h';
        // Every refresh fetches the full range from each server over SSH, so a new range starts paused.
        $this->live = false;
        $this->loadData();
    }

    public function updatedLive(): void
    {
        if ($this->live) {
            $this->pollData();
        }
    }

    /**
     * The poll target. The server decides the refresh rate, so a client cannot fetch faster
     * than once a minute or while live refresh is off.
     */
    public function pollData(): void
    {
        $seconds = $this->pollSeconds();
        if ($seconds === null) {
            return;
        }

        // One second of slack, so a poll that fires slightly early is not dropped.
        if (RateLimiter::attempt('metrics-poll:'.$this->getId(), 1, fn () => true, $seconds - 1) === false) {
            return;
        }

        $this->loadData();
    }

    /**
     * Seconds between live refreshes, or null when live refresh is off.
     */
    public function pollSeconds(): ?int
    {
        return $this->live ? 60 : null;
    }

    /**
     * @return Collection<int, Server>
     */
    protected function targetServers(): Collection
    {
        if ($this->serverUuid !== '') {
            return $this->servers->filter(fn (Server $s) => $s->uuid === $this->serverUuid)->values();
        }

        return $this->servers;
    }

    public function loadData(): void
    {
        $this->refreshServers();
        $this->normalizeContainerMetric();

        $data = $this->fleet()->handle($this->targetServers(), $this->range, $this->containerMetric,
            fn (Server $server): SentinelMetricsClient => $this->metricsClient($server));
        $this->serverRows = $data['serverRows'];
        $this->kpis = $data['kpis'];
        $this->containersRaw = $data['containersRaw'];
        $this->topContainers = $data['topContainers'];
        $this->chartData = $data['chartData'];

        $this->dispatch("refreshChartData-{$this->chartId}", $this->chartData);
    }

    protected function metricsClient(Server $server): SentinelMetricsClient
    {
        $server->settings->ensureValidSentinelToken();

        return app(SentinelMetricsClient::class, ['server' => $server]);
    }

    /**
     * Resolve a Sentinel container id (the resource uuid Sentinel keys by) to a
     * team-owned resource name, docker image, and metrics link, memoized. Shows the raw
     * id and no image when no team-owned resource matches, so a Sentinel id never
     * discloses another team's resource.
     *
     * @return array{name: string, image: ?string, link: ?string}
     */
    public function containerMeta(string $id): array
    {
        return $this->fleet()->containerMeta($id, array_column($this->containersRaw, 'id'));
    }

    public function placeholder(): View
    {
        return view('livewire.fleet.metrics-placeholder');
    }

    public function render(): View
    {
        return view('livewire.fleet.metrics');
    }
}
