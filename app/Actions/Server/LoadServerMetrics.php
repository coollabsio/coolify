<?php

namespace App\Actions\Server;

use App\Models\Node;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The series of the "Metrics" page of a server, read from Sentinel for the last `$minutes`. The Livewire page
 * (Livewire\Server\Charts::loadData()) and its Svelte version (Web\Server\ServerMetricsController::data()) use it, and
 * the "Metrics" page of a cluster server in both versions.
 */
class LoadServerMetrics
{
    use AsAction;

    /** The time ranges of the page, in minutes. */
    public const INTERVALS = [5, 10, 30, 60, 720, 10080, 43200];

    /**
     * @return array{cpuSeries: mixed, memorySeries: mixed, diskSeries: mixed, loadSeries: mixed, networkRxSeries: mixed, networkTxSeries: mixed}
     */
    public function handle(Server|Node $server, int $minutes): array
    {
        $server->prefetchMetrics(['cpu', 'memory', 'disk', 'load', 'network'], $minutes);
        $cpuMetrics = $server->getCpuMetrics($minutes);
        $memoryMetrics = $server->getMemoryMetrics($minutes);
        // Disk/network/load arrived in a later Sentinel; fetch each optionally so an
        // older Sentinel (which 404s them) still shows CPU and memory.
        $diskMetrics = $this->optionalMetric(fn () => $server->getDiskMetrics($minutes));
        $loadMetrics = $this->optionalMetric(fn () => $server->getLoadMetrics($minutes));
        $networkMetrics = $this->optionalMetric(fn () => $server->getNetworkMetrics($minutes)) ?? [];

        return [
            'cpuSeries' => $cpuMetrics,
            'memorySeries' => $memoryMetrics,
            'diskSeries' => $diskMetrics,
            'loadSeries' => $loadMetrics,
            'networkRxSeries' => $networkMetrics['rx'] ?? [],
            'networkTxSeries' => $networkMetrics['tx'] ?? [],
        ];
    }

    /**
     * Fetch a metric that may not exist on an older Sentinel; a failure yields null
     * rather than breaking the whole chart refresh.
     */
    private function optionalMetric(callable $fetch): mixed
    {
        try {
            return $fetch();
        } catch (\Throwable) {
            return null;
        }
    }
}
