<?php

namespace App\Actions\Server;

use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The CPU and memory usage of the last 10 minutes for the small chart of a server card. The Livewire chart
 * (Livewire\Dashboard\ServerMetricsChart) and its Svelte version (Web\ServerController::dashboardMetrics()) use
 * this action. The caller authorizes the user.
 */
class LoadDashboardMetrics
{
    use AsAction;

    /**
     * Null when the server is not functional or Sentinel did not answer; the chart then keeps its data.
     *
     * @return array{cpu: array<int, mixed>|null, memory: array<int, mixed>|null}|null
     */
    public function handle(Server $server): ?array
    {
        if (! $server->isFunctional()) {
            return null;
        }

        try {
            $server->prefetchMetrics(['cpu', 'memory'], 10);

            return [
                'cpu' => $server->getCpuMetrics(10),
                'memory' => $server->getMemoryMetrics(10),
            ];
        } catch (\Throwable $e) {
            report($e);

            return null;
        }
    }
}
