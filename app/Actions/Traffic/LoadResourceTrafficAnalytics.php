<?php

namespace App\Actions\Traffic;

use App\Enums\TrafficIpMode;
use App\Models\Application;
use App\Models\Service;
use App\Services\SentinelTrafficClient;
use App\Services\TrafficAnalyticsAggregator;
use App\Services\TrafficResource;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The traffic analytics of one application or service for a range: Livewire Project\Shared\ResourceTrafficAnalytics
 * ::loadData() and its Svelte endpoint (Sections\AnalyticsSection::data()). Sentinel's resource scope merges every key
 * of the resource exactly in one docker exec; a Sentinel before 1.0.2 falls back to all keys, merged here
 * (approximate). The caller authorizes `view` on the resource.
 */
class LoadResourceTrafficAnalytics
{
    use AsAction;

    /** The breakdown dimensions of the resource analytics tab. */
    public const DIMENSIONS = ['country', 'city', 'referer', 'browser', 'os', 'device', 'protocol', 'cache', 'status', 'agent', 'ip', 'useragent'];

    /**
     * @param  list<string>  $dimensions
     * @return array{ipMode: string, overview: array<string, mixed>, latencyApproximate: bool, uniquesApproximate: bool, topPaths: array<int, mixed>, breakdowns: array<string, array<int, array<string, mixed>>>, attribution: string|null, series: array<int, array<string, int>>}
     */
    public function handle(Application|Service $model, string $range, array $dimensions = self::DIMENSIONS): array
    {
        $resource = TrafficResource::for($model);
        [$from, $to] = SentinelTrafficClient::rangeWindow($range);
        $server = $resource->server();
        $client = app(SentinelTrafficClient::class, ['server' => $server]);
        $ipMode = $server ? TrafficIpMode::forServer($server) : TrafficIpMode::Full;

        $aggregator = new TrafficAnalyticsAggregator($ipMode->breakdownDimensions($dimensions));
        $aggregator->collectResource($client, $resource->uuid(), $from, $to, $range, fn (string $appKey) => $resource->domainForKey($appKey));

        $result = $aggregator->overview();

        return [
            'ipMode' => $ipMode->value,
            'overview' => $result['overview']->toArray(),
            'latencyApproximate' => $result['latencyApproximate'],
            'uniquesApproximate' => $result['uniquesApproximate'],
            'topPaths' => $aggregator->topPaths(),
            'breakdowns' => $aggregator->breakdowns(),
            'attribution' => $aggregator->attribution(),
            'series' => $aggregator->series(),
        ];
    }
}
