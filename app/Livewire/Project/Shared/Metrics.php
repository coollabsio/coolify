<?php

namespace App\Livewire\Project\Shared;

use App\Actions\Shared\LoadResourceMetrics;
use App\Support\ResourceMetricsContainers;
use Illuminate\Support\Facades\RateLimiter;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Metrics extends Component
{
    public $resource;

    public $chartId = 'metrics';

    public $data;

    public $categories;

    public int $interval = 5;

    public bool $live = true;

    /**
     * Running containers of a Docker Compose application: compose service names keyed by Sentinel container name.
     *
     * @var array<string, string>
     */
    #[Locked]
    public array $containers = [];

    #[Locked]
    public bool $containersLoaded = false;

    public ?string $container = null;

    public function loadData()
    {
        try {
            $container = null;
            if ($this->isDockerCompose()) {
                if (! $this->isRunning()) {
                    return;
                }
                $this->loadContainers();
                if (! array_key_exists($this->container ?? '', $this->containers)) {
                    return;
                }
                $container = $this->container;
            }

            $metrics = LoadResourceMetrics::run($this->resource, $this->interval, $container);
            $this->dispatch("refreshChartData-{$this->chartId}-cpu", [
                'seriesData' => $metrics['cpu'],
            ]);
            $this->dispatch("refreshChartData-{$this->chartId}-memory", [
                'seriesData' => $metrics['memory'],
            ]);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function setInterval()
    {
        $this->loadData();
    }

    /**
     * Ranges up to one hour refresh live by default. Longer ranges load once, because each
     * refresh fetches the full range from Sentinel over SSH; the user can still turn live on.
     */
    public function updatedInterval(): void
    {
        $this->live = $this->interval <= 60;
    }

    public function updatedLive(): void
    {
        if ($this->live) {
            $this->pollData();
        }
    }

    /**
     * The poll target. The server decides the refresh rate, so a client cannot fetch faster
     * than the range allows or while live refresh is off.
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
     * Seconds between live refreshes, or null when live refresh is off. Short ranges refresh
     * every 5 seconds; longer ranges change slowly, so they refresh every minute.
     */
    public function pollSeconds(): ?int
    {
        if (! $this->live) {
            return null;
        }

        return $this->interval <= 60 ? 5 : 60;
    }

    public function isRunning(): bool
    {
        return ResourceMetricsContainers::isRunning($this->resource);
    }

    private function isDockerCompose(): bool
    {
        return ResourceMetricsContainers::isDockerCompose($this->resource);
    }

    private function loadContainers(): void
    {
        $this->containers = ResourceMetricsContainers::running($this->resource);
        $this->containersLoaded = true;
        if ($this->containers !== []) {
            $this->container = ResourceMetricsContainers::choose($this->containers, $this->container);
        }
    }

    public function render()
    {
        return view('livewire.project.shared.metrics', [
            'containerOptions' => collect($this->containers)
                ->map(fn ($service, $container) => ['value' => $container, 'label' => $service])
                ->values()
                ->all(),
        ]);
    }
}
