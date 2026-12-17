<?php

namespace App\Actions\Fleet;

use App\Livewire\Concerns\BuildsMetricsChartPayload;
use App\Models\Application;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Services\FleetMetricsAggregator;
use App\Services\SentinelMetricsClient;
use Closure;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The data of the Metrics page of the current team: the metrics-enabled servers, and their current usage and history
 * from Sentinel. The Livewire page (Livewire\Fleet\Metrics) and its Svelte version (Web\Fleet\MetricsController) use
 * one instance per request: it caches the names of the containers.
 */
class LoadFleetMetrics
{
    use AsAction;
    use BuildsMetricsChartPayload;

    public const RANGES = ['24h', '7d', '30d'];

    public const CONTAINER_METRICS = ['cpu', 'memory', 'disk', 'network'];

    /** The range of the chart payload of BuildsMetricsChartPayload. */
    public string $range = '24h';

    /** @var array<string, array{name: string, image: ?string, link: ?string}> */
    private array $containerMetaCache = [];

    /**
     * The metrics-enabled servers of the current team (each authorized with `view`), and the names of the servers
     * where the user can turn metrics on, filled only when no server has metrics.
     *
     * @return array{servers: Collection<int, Server>, enableableServers: array<int, string>, serverOptions: array<string, string>}
     */
    public function servers(): array
    {
        abort_unless(currentTeam() !== null, 403);
        $teamServers = Server::ownedByCurrentTeam()->get();
        $servers = $teamServers
            ->filter(fn (Server $server) => $server->isMetricsEnabled())
            ->values();

        foreach ($servers as $server) {
            Gate::authorize('view', $server);
        }

        return [
            'servers' => $servers,
            'enableableServers' => $servers->isEmpty()
                ? $this->serversWithoutMetrics($teamServers)->pluck('name')->all()
                : [],
            'serverOptions' => $servers
                ->mapWithKeys(fn (Server $server) => [$server->uuid => $server->name])
                ->all(),
        ];
    }

    /**
     * Servers that can report metrics, have them off, are reachable, and that the user can change.
     * An unreachable server cannot start Sentinel, so it stays out.
     *
     * @param  Collection<int, Server>  $teamServers
     * @return Collection<int, Server>
     */
    public function serversWithoutMetrics(Collection $teamServers): Collection
    {
        return $teamServers
            ->filter(fn (Server $server) => ! $server->isMetricsEnabled()
                && $server->isSentinelEnabled()
                && auth()->user()->can('update', $server)
                && $server->isFunctional())
            ->values();
    }

    /**
     * Turns metrics on for every server of serversWithoutMetrics() and restarts Sentinel there. One failed server
     * does not stop the others.
     *
     * @return array{enabled: int, failed: array<int, string>}|null Null when no server can turn metrics on.
     */
    public function enable(): ?array
    {
        abort_unless(currentTeam() !== null, 403);
        $servers = $this->serversWithoutMetrics(Server::ownedByCurrentTeam()->get());
        if ($servers->isEmpty()) {
            return null;
        }

        $failed = [];
        foreach ($servers as $server) {
            try {
                $server->settings->is_metrics_enabled = true;
                // Saved quietly: Sentinel is started below, so the settings hook must not start it a second time.
                // In an open transaction, a savepoint keeps a failed write from stopping the other servers on PostgreSQL.
                ServerSetting::query()->withSavepointIfNeeded(fn () => $server->settings->saveQuietly());
                auditLog('ui.server.sentinel.updated', [
                    'team_id' => $server->team_id,
                    'server_uuid' => $server->uuid,
                    'server_name' => $server->name,
                    'changed_fields' => ['is_metrics_enabled'],
                ]);
                $server->restartSentinel();
            } catch (\Throwable $e) {
                report($e);
                $failed[] = $server->name;
            }
        }

        return ['enabled' => $servers->count() - count($failed), 'failed' => $failed];
    }

    /**
     * Reads the current usage and the history of the target servers.
     *
     * @param  Collection<int, Server>  $targets
     * @param  (Closure(Server): SentinelMetricsClient)|null  $clientFor
     * @return array{serverRows: array<int, array<string, mixed>>, kpis: array<string, mixed>, containersRaw: array<int, array<string, mixed>>, topContainers: array<int, array<string, mixed>>, chartData: array<string, mixed>}
     */
    public function handle(Collection $targets, string $range, string $containerMetric, ?Closure $clientFor = null): array
    {
        $clientFor ??= function (Server $server): SentinelMetricsClient {
            $server->settings->ensureValidSentinelToken();

            return app(SentinelMetricsClient::class, ['server' => $server]);
        };

        $rows = [];
        $containers = [];
        $series = ['cpu' => [], 'memory' => [], 'disk' => [], 'load' => [], 'networkRx' => [], 'networkTx' => []];

        $clients = [];
        foreach ($targets as $server) {
            // Coolify does not connect to an unreachable server.
            if ($server->isFunctional()) {
                $clients[$server->uuid] = $clientFor($server);
            }
        }
        SentinelMetricsClient::prefetchConcurrently($clients, $range);

        foreach ($targets as $server) {
            $client = $clients[$server->uuid] ?? null;
            $summary = $client === null ? null : $this->attempt(fn () => $client->summary());
            foreach (['cpu', 'memory', 'disk', 'load'] as $metric) {
                // A Sentinel without a summary endpoint still has cpu and memory history.
                $read = $client !== null && ($summary !== null || in_array($metric, ['cpu', 'memory'], true));
                $series[$metric][] = $read ? ($this->attempt(fn () => $client->history($metric, $range)) ?? []) : [];
            }

            if ($summary === null) {
                $rows[] = $this->rowWithoutMetrics($server);

                continue;
            }

            $current = $this->attempt(fn () => $client->containersCurrent()) ?? [];
            $rows[] = array_merge(
                $summary,
                ['uuid' => $server->uuid, 'name' => $server->name, 'online' => true, 'reporting' => true, 'containers' => count($current)]
            );

            foreach ($current as $c) {
                $containers[] = array_merge($c, ['server' => $server->name, 'serverUuid' => $server->uuid]);
            }

            $net = $this->attempt(fn () => $client->networkHistory($range)) ?? ['rx' => [], 'tx' => []];
            $series['networkRx'][] = $net['rx'];
            $series['networkTx'][] = $net['tx'];
        }

        $this->range = $range;

        return [
            'serverRows' => $rows,
            'kpis' => FleetMetricsAggregator::fleetKpis($rows),
            'containersRaw' => $containers,
            'topContainers' => FleetMetricsAggregator::rankContainers($containers, $containerMetric),
            'chartData' => $this->buildChartPayload($series),
        ];
    }

    /**
     * Resolve a Sentinel container id (the resource uuid Sentinel keys by) to a team-owned resource name, docker
     * image, and metrics link, memoized. Shows the raw id and no image when no team-owned resource matches, so a
     * Sentinel id never discloses another team's resource.
     *
     * @param  array<int, string>  $knownIds  every listed container id, resolved together with $id
     * @return array{name: string, image: ?string, link: ?string}
     */
    public function containerMeta(string $id, array $knownIds = []): array
    {
        if (! isset($this->containerMetaCache[$id])) {
            // Resolve every listed container at once, not one lookup per table row.
            $this->resolveContainerMeta([...$knownIds, $id]);
        }

        return $this->containerMetaCache[$id];
    }

    /**
     * One failed metric must not fail the others.
     */
    private function attempt(Closure $read): mixed
    {
        try {
            return $read();
        } catch (\Throwable) {
            return null;
        }
    }

    /**
     * A server whose Sentinel returned no current metrics. It is online when Coolify can reach it,
     * because a failed metrics request does not mean that the server is down.
     *
     * @return array<string, mixed>
     */
    private function rowWithoutMetrics(Server $server): array
    {
        return [
            'uuid' => $server->uuid, 'name' => $server->name, 'online' => (bool) $server->isFunctional(), 'reporting' => false,
            'cpu' => null, 'memUsed' => null, 'memTotal' => null,
            'diskUsed' => null, 'diskTotal' => null, 'diskPercent' => null,
            'load1' => null, 'netRx' => null, 'netTx' => null, 'containers' => null,
        ];
    }

    /**
     * @param  array<int, string>  $ids
     */
    private function resolveContainerMeta(array $ids): void
    {
        $ids = array_values(array_diff(array_unique($ids), array_keys($this->containerMetaCache)));
        $teamId = currentTeam()?->id;
        $resources = $teamId === null ? [] : $this->teamResourcesByUuid($ids, $teamId);

        foreach ($ids as $id) {
            $resource = $resources[$id] ?? null;
            $image = $resource ? (data_get($resource, 'docker_registry_image_name') ?: data_get($resource, 'image')) : null;
            $link = null;
            if ($resource instanceof Application && data_get($resource, 'environment.project.uuid')) {
                $link = route('project.application.metrics', [
                    'project_uuid' => $resource->environment->project->uuid,
                    'environment_uuid' => $resource->environment->uuid,
                    'application_uuid' => $resource->uuid,
                ]);
            }

            $this->containerMetaCache[$id] = [
                'name' => $resource?->name ?? $id,
                'image' => $image ?: null,
                'link' => $link,
            ];
        }
    }

    /**
     * The team's resources with these uuids, one query per resource type.
     *
     * @param  array<int, string>  $uuids
     * @return array<string, mixed> uuid => resource
     */
    private function teamResourcesByUuid(array $uuids, int $teamId): array
    {
        $found = [];
        foreach ([Application::class, Service::class, ...array_values(STANDALONE_DATABASE_MODELS), ServiceDatabase::class] as $model) {
            $missing = array_values(array_diff($uuids, array_keys($found)));
            if ($missing === []) {
                break;
            }
            $teamPath = $model === ServiceDatabase::class ? 'service.environment.project' : 'environment.project';
            $model::query()
                ->whereIn('uuid', $missing)
                ->whereRelation($teamPath, 'team_id', $teamId)
                ->with($teamPath)
                ->get()
                ->each(function ($resource) use (&$found) {
                    $found[$resource->uuid] = $resource;
                });
        }

        return $found;
    }
}
