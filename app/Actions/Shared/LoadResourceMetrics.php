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
     * @param  ?string  $container  The Sentinel container name of one service of a Docker Compose application.
     * @return array{cpu: array<int, mixed>|null, memory: array<int, mixed>|null}
     */
    public function handle(Model $resource, int $minutes, ?string $container = null): array
    {
        $resource->prefetchMetrics(['cpu', 'memory'], $minutes, $container);

        return [
            'cpu' => $resource->getCpuMetrics($minutes, container: $container),
            'memory' => $resource->getMemoryMetrics($minutes, container: $container),
        ];
    }
}
