<?php

namespace App\Actions\Traffic;

use App\Enums\TrafficIpMode;
use App\Livewire\Concerns\BuildsTrafficChartPayload;
use App\Models\Application;
use App\Models\Server;
use App\Models\Service;
use App\Services\SentinelTrafficClient;
use App\Services\TrafficAnalyticsAggregator;
use App\Services\TrafficResource;
use Closure;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Log;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The data of the Analytics page of the current team: the servers and filters, and the traffic from Sentinel for the
 * selected server, application or service, and range. The Livewire page (Livewire\Analytics) and its Svelte version
 * (Web\Fleet\AnalyticsController) use one instance per request: it caches the team resources and the key names.
 */
class LoadTrafficAnalytics
{
    use AsAction;
    use BuildsTrafficChartPayload;

    public const RANGES = ['24h', '7d', '30d'];

    /**
     * Upper bound on per-app overviews fetched for the leaderboard, so a server with a huge
     * number of recorded apps can't reintroduce a per-app round-trip storm. Truncation is
     * logged rather than silently swallowed.
     */
    private const MAX_LEADERBOARD_APPS = 200;

    /** @var array<int, string> */
    private const BREAKDOWN_DIMENSIONS = ['country', 'city', 'referer', 'browser', 'os', 'device', 'protocol', 'cache', 'status', 'agent', 'ip', 'useragent'];

    /** The status buckets and breakdowns that the chart payload of BuildsTrafficChartPayload reads. */
    public array $series = [];

    public array $breakdowns = [];

    public string $range = '24h';

    /**
     * Per-request cache of Sentinel key => display metadata.
     *
     * @var array<string, array{uuid: string, name: string, domain: ?string, rowDomain: ?string, link: ?string, isService: bool}>
     */
    private array $appMetaCache = [];

    /**
     * Every Application and Service of the current team by uuid; the only source used to name Sentinel keys, so a
     * key never resolves to another team's resource.
     *
     * @var array<string, TrafficResource>|null
     */
    private ?array $teamResources = null;

    /**
     * The servers of the page: the scoped server (404 when it is not a server of the current team), or every
     * traffic-enabled server of the team with the servers that could turn it on (the nudge).
     *
     * @return array{servers: Collection<int, Server>, serverOptions: array<string, string>, eligibleDisabledServers: array<int, array{uuid: string, name: string}>, nudgeKey: string, serverUuid: string}
     */
    public function scope(?string $scopedServerUuid, string $serverUuid): array
    {
        $allServers = Server::ownedByCurrentTeamCached();

        if ($scopedServerUuid !== null) {
            $server = $allServers->firstWhere('uuid', $scopedServerUuid);
            abort_if($server === null, 404);

            return [
                'servers' => $server->isTrafficAnalyticsEnabled() ? collect([$server]) : collect(),
                'serverOptions' => [$server->uuid => $server->name],
                'eligibleDisabledServers' => [],
                'nudgeKey' => '',
                'serverUuid' => $server->uuid,
            ];
        }

        $servers = $allServers
            ->filter(fn (Server $server) => $server->isTrafficAnalyticsEnabled())
            ->values();
        $serverOptions = $servers
            ->mapWithKeys(fn (Server $server) => [$server->uuid => $server->name])
            ->all();
        $eligibleDisabled = $allServers
            ->filter(fn (Server $server) => ! $server->isTrafficAnalyticsEnabled()
                && ! $server->isSwarm()
                && ! $server->isBuildServer())
            ->values();

        return [
            'servers' => $servers,
            'serverOptions' => $serverOptions,
            'eligibleDisabledServers' => $eligibleDisabled
                ->map(fn (Server $server) => ['uuid' => $server->uuid, 'name' => $server->name])
                ->all(),
            'nudgeKey' => substr(md5($eligibleDisabled->pluck('uuid')->sort()->implode(',')), 0, 12),
            // A bookmarked ?server= may point at a server that is no longer enabled.
            'serverUuid' => $serverUuid !== '' && ! array_key_exists($serverUuid, $serverOptions) ? '' : $serverUuid,
        ];
    }

    /**
     * The application/service filter, scoped to the selected server: a flat uuid => name map (to validate a
     * bookmarked ?app=) and listbox options grouped under project headers. Services carry a "(Service)" suffix.
     *
     * @param  Collection<int, Server>  $servers
     * @return array{appOptions: array<string, string>, appGroupedOptions: array<int, array{value: string, label: string, header?: bool}>}
     */
    public function appOptions(Collection $servers, string $serverUuid): array
    {
        $enabledUuids = $servers->pluck('uuid');

        $resources = collect($this->teamResources())
            ->filter(function (TrafficResource $resource) use ($enabledUuids, $serverUuid): bool {
                $resourceServerUuid = $resource->server()?->uuid;

                if (! $resourceServerUuid || ! $enabledUuids->contains($resourceServerUuid)) {
                    return false;
                }

                return $serverUuid === '' || $resourceServerUuid === $serverUuid;
            });

        $options = $resources->mapWithKeys(fn (TrafficResource $resource) => [$resource->uuid() => $resource->name()])->all();
        asort($options);

        $grouped = [];
        $byProject = $resources
            ->groupBy(fn (TrafficResource $resource) => $resource->projectName())
            ->sortKeys();

        foreach ($byProject as $projectName => $projectResources) {
            $grouped[] = ['value' => '__group_'.md5($projectName), 'label' => $projectName, 'header' => true];
            foreach ($projectResources->sortBy(fn (TrafficResource $resource) => $resource->name()) as $resource) {
                $grouped[] = [
                    'value' => $resource->uuid(),
                    'label' => $resource->isService() ? $resource->name().' (Service)' : $resource->name(),
                ];
            }
        }

        return ['appOptions' => $options, 'appGroupedOptions' => $grouped];
    }

    /**
     * Loads the traffic of the selected filters from Sentinel. Null when the page has no traffic-enabled server;
     * `data` is null when no server returned an overview.
     *
     * @param  Collection<int, Server>  $servers  the servers of scope()
     * @param  (Closure(Server): SentinelTrafficClient)|null  $clientFor
     * @return array{ipMode: string, data: array{overview: array<string, mixed>, latencyApproximate: bool, uniquesApproximate: bool, topApps: array, topHosts: array, topPaths: array, breakdowns: array, attribution: ?string, series: array}|null}|null
     */
    public function handle(Collection $servers, ?string $scopedServerUuid, string $serverUuid, string $appUuid, string $range, ?Closure $clientFor = null): ?array
    {
        foreach ($servers as $server) {
            Gate::authorize('viewTrafficAnalytics', $server);
        }

        if ($servers->isEmpty()) {
            return null;
        }

        $clientFor ??= fn (Server $server): SentinelTrafficClient => app(SentinelTrafficClient::class, ['server' => $server]);
        [$from, $to] = SentinelTrafficClient::rangeWindow($range);
        // A selected application or service is queried in Sentinel's resource scope, or under
        // all of its keys on a Sentinel without resource routes (before 1.0.2).
        $resource = $appUuid !== '' ? ($this->teamResources()[$appUuid] ?? null) : null;
        $targets = $this->targetServers($servers, $scopedServerUuid, $serverUuid, $appUuid);
        $domainForKey = fn (string $key): ?string => $this->appMeta($key)['domain'];
        $ipMode = TrafficIpMode::forServers($targets);
        $dimensions = $ipMode->breakdownDimensions(self::BREAKDOWN_DIMENSIONS);

        $aggregator = new TrafficAnalyticsAggregator($dimensions);
        $appRows = [];
        $hostTotals = [];

        $clients = $targets->mapWithKeys(fn (Server $server) => [$server->uuid => $clientFor($server)]);
        if ($resource === null) {
            SentinelTrafficClient::prefetchServerWideConcurrently($clients, $from, $to, $range, appsLimit: self::MAX_LEADERBOARD_APPS);
        }

        foreach ($targets as $server) {
            try {
                $client = $clients[$server->uuid];

                if ($resource !== null) {
                    // One server in Sentinel's resource scope is exact; a merge across servers
                    // or the per-key fallback (Sentinel before 1.0.2) stays approximate.
                    $aggregator->collectResource($client, $resource->uuid(), $from, $to, $range, $domainForKey);

                    continue;
                }

                // Warm every server-wide endpoint, including the leaderboard's per-key
                // overviews, in one dashboard fetch; the per-call methods below then read
                // from cache.
                $leaderboardKeys = $client->prefetchServerWide(null, $from, $to, $dimensions, $range, appsLimit: self::MAX_LEADERBOARD_APPS);

                if (count($leaderboardKeys) > self::MAX_LEADERBOARD_APPS) {
                    Log::warning('Traffic analytics leaderboard truncated', [
                        'server' => $server->uuid,
                        'total' => count($leaderboardKeys),
                        'shown' => self::MAX_LEADERBOARD_APPS,
                    ]);
                    $leaderboardKeys = array_slice($leaderboardKeys, 0, self::MAX_LEADERBOARD_APPS);
                }

                $aggregator->collect($client, null, $from, $to, $range, $domainForKey);

                // Leaderboard: fold every key into its owning team resource (compose services
                // and previews into their application or service); unknown keys stay raw.
                foreach ($leaderboardKeys as $key) {
                    $keyOverview = $client->overview($key, $from, $to)->toArray();
                    $requests = (int) ($keyOverview['requests'] ?? 0);
                    $bandwidth = (int) ($keyOverview['bytesIn'] ?? 0) + (int) ($keyOverview['bytesOut'] ?? 0);
                    $meta = $this->appMeta($key);

                    $appRows[$meta['uuid']] ??= [
                        'uuid' => $meta['uuid'],
                        'name' => $meta['name'],
                        'domain' => $meta['rowDomain'],
                        'link' => $meta['link'],
                        'isService' => $meta['isService'],
                        'requests' => 0,
                        'bandwidth' => 0,
                    ];
                    $appRows[$meta['uuid']]['requests'] += $requests;
                    $appRows[$meta['uuid']]['bandwidth'] += $bandwidth;

                    // Top hosts: fold per-key volume up to the served hostname. Keys without
                    // a configured domain collapse into one "Unknown host" row.
                    $host = $meta['domain'] ?? '';
                    $hostTotals[$host] ??= ['host' => $host, 'requests' => 0, 'bandwidth' => 0];
                    $hostTotals[$host]['requests'] += $requests;
                    $hostTotals[$host]['bandwidth'] += $bandwidth;
                }
            } catch (\Throwable $e) {
                // Skip unreachable/failed servers so one bad server doesn't break the whole view.
                continue;
            }
        }

        if (! $aggregator->hasOverview()) {
            return ['ipMode' => $ipMode->value, 'data' => null];
        }

        $result = $aggregator->overview();

        return [
            'ipMode' => $ipMode->value,
            'data' => [
                'overview' => $result['overview']->toArray(),
                'latencyApproximate' => $result['latencyApproximate'],
                'uniquesApproximate' => $result['uniquesApproximate'],
                'topApps' => TrafficAnalyticsAggregator::topByRequests(array_values($appRows)),
                'topHosts' => TrafficAnalyticsAggregator::topByRequests(array_values($hostTotals)),
                'topPaths' => $aggregator->topPaths(),
                'breakdowns' => $aggregator->breakdowns(),
                'attribution' => $aggregator->attribution(),
                'series' => $aggregator->series(),
            ],
        ];
    }

    /**
     * Payload for the status chart: the stacked-area time series, the KPI sparklines, the globe markers, and the
     * device donut.
     *
     * @param  array<int, array<string, mixed>>  $series
     * @param  array<string, array<int, array<string, mixed>>>  $breakdowns
     * @return array<string, mixed>
     */
    public function chartPayload(array $series, array $breakdowns, string $range): array
    {
        $this->series = $series;
        $this->breakdowns = $breakdowns;
        $this->range = $range;
        $device = $this->deviceChartData();

        return [
            'range' => $range,
            'timeSeries' => [
                'categories' => array_column($series, 'bucket'),
                'requests' => $this->requestsSpark(),
                's2xx' => array_column($series, 's2xx'),
                's3xx' => array_column($series, 's3xx'),
                's4xx' => array_column($series, 's4xx'),
                's5xx' => array_column($series, 's5xx'),
            ],
            'requestsSpark' => $this->requestsSpark(),
            'sparkCategories' => array_column($series, 'bucket'),
            'errorsSpark' => $this->errorsSpark(),
            'bandwidthSpark' => $this->bandwidthSpark(),
            'uniquesSpark' => $this->uniquesSpark(),
            'latencySpark' => $this->latencySpark(),
            'geo' => $this->geoMarkers(),
            'deviceLabels' => $device['labels'],
            'deviceSeries' => $device['series'],
        ];
    }

    /**
     * Servers this view queries, honoring the active server/app filters.
     *
     * @param  Collection<int, Server>  $servers
     * @return Collection<int, Server>
     */
    private function targetServers(Collection $servers, ?string $scopedServerUuid, string $serverUuid, string $appUuid): Collection
    {
        if ($scopedServerUuid !== null) {
            return $servers;
        }

        if ($appUuid !== '') {
            $server = ($this->teamResources()[$appUuid] ?? null)?->server();

            return $server && $servers->contains(fn (Server $s) => $s->uuid === $server->uuid)
                ? collect([$server])
                : collect();
        }

        if ($serverUuid !== '') {
            return $servers->filter(fn (Server $s) => $s->uuid === $serverUuid)->values();
        }

        return $servers;
    }

    /**
     * Every Application and Service of the current team, keyed by uuid. Loaded once per
     * request with the relations the filter, links, and domain lookups need.
     *
     * @return array<string, TrafficResource>
     */
    private function teamResources(): array
    {
        if ($this->teamResources !== null) {
            return $this->teamResources;
        }

        $resources = [];
        foreach (Application::ownedByCurrentTeam()->with(['environment.project', 'destination.server'])->get() as $application) {
            $resources[$application->uuid] = TrafficResource::for($application);
        }
        foreach (Service::ownedByCurrentTeam()->with(['environment.project', 'server', 'applications'])->get() as $service) {
            $resources[$service->uuid] = TrafficResource::for($service);
        }

        return $this->teamResources = $resources;
    }

    /**
     * Resolve a Sentinel key to its owning team resource: row id (resource uuid), name,
     * key-specific domain (compose service / preview), primary domain for the leaderboard
     * row, and analytics link. A key that no team resource owns keeps the raw key as its
     * name and no domain or link, so a Sentinel-reported key never discloses another
     * team's resource.
     *
     * @return array{uuid: string, name: string, domain: ?string, rowDomain: ?string, link: ?string, isService: bool}
     */
    private function appMeta(string $key): array
    {
        if (isset($this->appMetaCache[$key])) {
            return $this->appMetaCache[$key];
        }

        $resources = $this->teamResources();
        $owner = null;
        foreach (SentinelTrafficClient::candidateOwnerUuids($key) as $candidate) {
            if (isset($resources[$candidate])) {
                $owner = $resources[$candidate];
                break;
            }
        }

        if ($owner === null) {
            return $this->appMetaCache[$key] = [
                'uuid' => $key,
                'name' => $key,
                'domain' => null,
                'rowDomain' => null,
                'link' => null,
                'isService' => false,
            ];
        }

        return $this->appMetaCache[$key] = [
            'uuid' => $owner->uuid(),
            'name' => $owner->name(),
            'domain' => $owner->domainForKey($key),
            'rowDomain' => $owner->primaryDomain(),
            'link' => $owner->analyticsLink(),
            'isService' => $owner->isService(),
        ];
    }
}
