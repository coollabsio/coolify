<?php

namespace App\Actions\Shared;

use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The CPU and memory series of an application or a standalone database for the last `$minutes`, read from Sentinel.
 * Livewire Project\Shared\Metrics::loadData() and its Svelte endpoint (Sections\MetricsSection::data()) use it.
 */
class LoadResourceMetrics
{
    use AsAction;

    /**
     * @return array{cpu: array<int, mixed>|null, memory: array<int, mixed>|null}
     */
    public function handle(Model $resource, int $minutes): array
    {
        $resource->prefetchMetrics(['cpu', 'memory'], $minutes);

        return [
            'cpu' => $resource->getCpuMetrics($minutes),
            'memory' => $resource->getMemoryMetrics($minutes),
        ];
    }
}
