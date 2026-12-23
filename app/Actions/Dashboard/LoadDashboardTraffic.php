<?php

namespace App\Actions\Dashboard;

use App\Models\Server;
use App\Services\SentinelTrafficClient;
use App\Services\TrafficAnalyticsAggregator;
use Closure;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Log;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Traffic analytics" of the dashboard: the overview and the per-bucket status series of a range, summed across the
 * servers with traffic analytics. Livewire\Dashboard\TrafficAnalytics and the Svelte dashboard
 * (Web\Dashboard\DashboardController) use this action. The caller authorizes viewTrafficAnalytics for each server.
 */
class LoadDashboardTraffic
{
    use AsAction;

    public const RANGES = ['24h', '7d', '30d'];

    /**
     * @param  Collection<int, Server>  $servers
     * @param  (Closure(Server): SentinelTrafficClient)|null  $client
     * @return array{overview: array<string, mixed>|null, latencyApproximate: bool, uniquesApproximate: bool, series: array<int, array<string, int>>}
     */
    public function handle(Collection $servers, string $range, ?Closure $client = null): array
    {
        $empty = ['overview' => null, 'latencyApproximate' => false, 'uniquesApproximate' => false, 'series' => []];
        if ($servers->isEmpty()) {
            return $empty;
        }

        $client ??= fn (Server $server): SentinelTrafficClient => app(SentinelTrafficClient::class, ['server' => $server]);
        [$from, $to] = SentinelTrafficClient::rangeWindow($range);

        $aggregator = new TrafficAnalyticsAggregator;

        foreach ($servers as $server) {
            try {
                $trafficClient = $client($server);

                $overview = $trafficClient->overview(null, $from, $to);
                // Per-bucket status series, summed across servers, for the sparklines.
                $series = $trafficClient->series(null, $range);

                $aggregator->addOverview($overview);
                $aggregator->addSeries($series);
            } catch (\Throwable $e) {
                // Skip unreachable/failed servers so one bad server doesn't break the whole summary.
                Log::debug('Traffic overview fetch failed', ['server' => $server->uuid, 'error' => $e->getMessage()]);

                continue;
            }
        }

        if (! $aggregator->hasOverview()) {
            // Every server's fetch failed; don't present an all-zero KPI panel as if it were real data.
            return $empty;
        }

        $result = $aggregator->overview();

        return [
            'overview' => $result['overview']->toArray(),
            'latencyApproximate' => $result['latencyApproximate'],
            'uniquesApproximate' => $result['uniquesApproximate'],
            'series' => $aggregator->series(),
        ];
    }
}
