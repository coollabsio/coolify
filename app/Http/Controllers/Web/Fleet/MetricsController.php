<?php

namespace App\Http\Controllers\Web\Fleet;

use App\Actions\Fleet\LoadFleetMetrics;
use App\Http\Controllers\Controller;
use App\Models\Server;
use App\Support\Metrics\PressureLevel;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;

/**
 * The Svelte (Inertia) version of the Metrics page (Livewire\Fleet\Metrics). Like the Livewire page, any user with
 * team-wide access opens it (route middleware access.team-wide) for the current team; every metrics-enabled server
 * needs `view`, and "Enable metrics" covers only the servers the user can `update` (LoadFleetMetrics). The state
 * loads as a deferred prop (the Livewire page is lazy); filter changes and live refresh read data() as JSON.
 */
class MetricsController extends Controller
{
    public function show(Request $request): Response
    {
        return Inertia::render('Fleet/Metrics', [
            'title' => 'Metrics | Coolify',
            'urls' => [
                'data' => route('metrics.data', absolute: false),
                'enable' => route('metrics.enable', absolute: false),
                'servers' => route('server.index', absolute: false),
            ],
            'metrics' => Inertia::defer(fn (): array => self::state($request)),
        ]);
    }

    /**
     * The state for the filters of the query (range, server, cmetric). With `poll`, the live refresh: every refresh
     * fetches the full range from each server over SSH, so the servers are read at most once a minute (Livewire
     * pollData()) for each session, team, and set of filters. A poll inside that minute, for example of a second
     * tab, gets the answer of the last poll.
     */
    public function data(Request $request): JsonResponse
    {
        $filters = $request->validate([
            'range' => ['nullable', 'string', 'max:10'],
            'server' => ['nullable', 'string', 'max:255'],
            'cmetric' => ['nullable', 'string', 'max:20'],
            'poll' => ['nullable', 'boolean'],
        ]);
        if (! $request->boolean('poll')) {
            return response()->json(self::state($request));
        }

        $key = 'metrics-poll:'.hash('sha256', json_encode([
            $request->session()->getId(),
            currentTeam()?->id,
            $filters['range'] ?? null,
            $filters['server'] ?? null,
            $filters['cmetric'] ?? null,
        ]));

        // The minute starts before the slow read, else the next poll of the page still gets this answer. One second
        // of slack, so a poll that fires slightly early reads the servers again.
        return response()->json(Cache::remember($key, now()->addSeconds(59), fn (): array => self::state($request)));
    }

    /**
     * enableMetrics() of the Livewire page: turns metrics on for every server of the team that the user can update
     * and that can report metrics, and restarts Sentinel there. Answers with the new state and the toasts.
     */
    public function enable(Request $request): JsonResponse
    {
        $toasts = [];
        try {
            $result = LoadFleetMetrics::make()->enable();
            if ($result !== null && $result['enabled'] > 0) {
                $toasts[] = ['type' => 'success', 'title' => 'Success', 'description' => e('Metrics enabled on '.$result['enabled'].' '.str('server')->plural($result['enabled']).'. Sentinel is starting, data shows in about one minute.')];
            }
            if ($result !== null && $result['failed'] !== []) {
                $toasts[] = ['type' => 'error', 'title' => 'Error', 'description' => e('Could not enable metrics on '.implode(', ', $result['failed']).'. Check the server settings and try again.')];
            }
        } catch (HttpExceptionInterface|AuthorizationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            report($e);
            $toasts[] = ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())];
        }

        return response()->json(['toasts' => $toasts, 'state' => self::state($request)]);
    }

    /**
     * The props of the Metrics page for the filters of the request (the #[Url] properties of the Livewire page).
     *
     * @return array<string, mixed>
     */
    public static function state(Request $request): array
    {
        $range = (string) $request->input('range', '24h');
        $range = in_array($range, LoadFleetMetrics::RANGES, true) ? $range : '24h';
        $containerMetric = (string) $request->input('cmetric', 'cpu');
        $containerMetric = in_array($containerMetric, LoadFleetMetrics::CONTAINER_METRICS, true) ? $containerMetric : 'cpu';

        $fleet = LoadFleetMetrics::make();
        $scope = $fleet->servers();
        $serverUuid = (string) $request->input('server', '');
        if ($serverUuid !== '' && ! array_key_exists($serverUuid, $scope['serverOptions'])) {
            $serverUuid = '';
        }
        $targets = $serverUuid === '' ? $scope['servers'] : $scope['servers']->filter(fn (Server $s) => $s->uuid === $serverUuid)->values();
        $data = $fleet->handle($targets, $range, $containerMetric);
        $knownIds = array_column($data['containersRaw'], 'id');
        $kpis = $data['kpis'];
        $enableable = $scope['enableableServers'];

        return [
            'range' => $range,
            'serverUuid' => $serverUuid,
            'containerMetric' => $containerMetric,
            'hasServers' => $scope['servers']->isNotEmpty(),
            'serverOptions' => collect($scope['serverOptions'])->map(fn (string $name, string $uuid): array => ['value' => $uuid, 'label' => $name])->values()->all(),
            'enableLabel' => $enableable === [] ? null : (count($enableable) === 1
                ? 'Enable metrics on '.Str::limit($enableable[0], 24)
                : 'Enable metrics on '.count($enableable).' servers'),
            'kpis' => [
                'serversOnline' => (int) ($kpis['serversOnline'] ?? 0),
                'serversTotal' => (int) ($kpis['serversTotal'] ?? 0),
                'serversReporting' => (int) ($kpis['serversReporting'] ?? 0),
                'needsAttention' => (int) ($kpis['needsAttention'] ?? 0),
                'cpuApproximate' => (bool) ($kpis['cpuApproximate'] ?? false),
                'cpu' => round($kpis['cpuAvg'] ?? 0).'%',
                'memory' => round($kpis['memPercent'] ?? 0).'%',
                'disk' => round($kpis['diskPercent'] ?? 0).'%',
                'network' => formatBytes(($kpis['netRx'] ?? 0) + ($kpis['netTx'] ?? 0)).'/s',
                'containers' => compactNumber($kpis['containers'] ?? 0),
            ],
            'hottest' => self::hottest($fleet, $data['topContainers'], $containerMetric, $knownIds),
            'serverRows' => self::serverRows($data['serverRows']),
            'topContainers' => self::containers($fleet, $data['topContainers'], $knownIds),
            'chartData' => $data['chartData'],
        ];
    }

    /**
     * The Containers tile: the busiest container by the container metric.
     *
     * @param  array<int, array<string, mixed>>  $top
     * @param  array<int, string>  $knownIds
     * @return array{name: string, value: string}|null
     */
    private static function hottest(LoadFleetMetrics $fleet, array $top, string $metric, array $knownIds): ?array
    {
        if ($top === []) {
            return null;
        }

        return [
            'name' => $fleet->containerMeta($top[0]['id'], $knownIds)['name'],
            'value' => match ($metric) {
                'memory' => formatBytes($top[0]['memUsed'] ?? 0),
                'disk' => formatBytes($top[0]['diskBytes'] ?? 0),
                'network' => formatBytes($top[0]['net'] ?? 0).'/s',
                default => round($top[0]['cpu'] ?? 0).'%',
            },
        ];
    }

    /**
     * The Servers table, by CPU (highest first), with the sort values of each column.
     *
     * @param  array<int, array<string, mixed>>  $rows
     * @return list<array<string, mixed>>
     */
    private static function serverRows(array $rows): array
    {
        $usage = fn (?float $percent, string $kind): array => [
            'text' => $percent === null ? '-' : round($percent).'%',
            'textClass' => PressureLevel::textClass(PressureLevel::for($percent, $kind)),
            'barClass' => PressureLevel::barClass(PressureLevel::for($percent, $kind)),
            'width' => $percent === null ? 0 : min(100, round($percent, 1)),
        ];

        return collect($rows)->sortByDesc(fn ($r) => $r['cpu'] ?? -1)->values()->map(function (array $row) use ($usage): array {
            $memPercent = ($row['memTotal'] ?? 0) ? round($row['memUsed'] / $row['memTotal'] * 100, 1) : null;

            return [
                'uuid' => $row['uuid'],
                'name' => $row['name'],
                'url' => route('server.metrics', ['server_uuid' => $row['uuid']], absolute: false),
                'online' => (bool) $row['online'],
                'reporting' => (bool) $row['reporting'],
                'cpu' => $usage($row['cpu'] === null ? null : (float) $row['cpu'], 'cpu'),
                'memory' => $usage($memPercent, 'memory'),
                'disk' => $usage($row['diskPercent'] === null ? null : (float) $row['diskPercent'], 'disk'),
                'load' => $row['load1'] === null ? '-' : number_format($row['load1'], 2),
                'network' => $row['netRx'] === null ? '-' : formatBytes($row['netRx'] + $row['netTx']).'/s',
                'containers' => $row['containers'] ?? '-',
                'sort' => [
                    'name' => $row['name'],
                    'cpu' => $row['cpu'],
                    'memory' => $memPercent,
                    'disk' => $row['diskPercent'],
                    'load' => $row['load1'],
                    'network' => $row['netRx'] === null ? null : $row['netRx'] + $row['netTx'],
                    'containers' => $row['containers'],
                ],
            ];
        })->all();
    }

    /**
     * The Hottest containers table.
     *
     * @param  array<int, array<string, mixed>>  $top
     * @param  array<int, string>  $knownIds
     * @return list<array<string, mixed>>
     */
    private static function containers(LoadFleetMetrics $fleet, array $top, array $knownIds): array
    {
        $metrics = ['cpu', 'memUsed', 'diskBytes', 'net'];
        $max = [];
        foreach ($metrics as $key) {
            $max[$key] = max(1, collect($top)->max($key) ?? 0);
        }

        return array_values(array_map(function (array $c) use ($fleet, $knownIds, $metrics, $max): array {
            $meta = $fleet->containerMeta($c['id'], $knownIds);
            $cells = [];
            foreach ($metrics as $key) {
                $pct = min(100, round(($c[$key] ?? 0) / $max[$key] * 100, 1));
                $cells[] = [
                    'key' => $key,
                    'pct' => $pct,
                    'text' => match ($key) {
                        'cpu' => round($c[$key] ?? 0).'%',
                        'net' => formatBytes($c[$key] ?? 0).'/s',
                        default => formatBytes($c[$key] ?? 0),
                    },
                ];
            }

            return [
                'key' => ($c['serverUuid'] ?? $c['server']).'-'.$c['id'],
                'name' => $meta['name'],
                'image' => $meta['image'],
                'link' => $meta['link'] === null ? null : parse_url($meta['link'], PHP_URL_PATH),
                'server' => $c['server'],
                'cells' => $cells,
                'sort' => ['name' => $meta['name'], 'server' => $c['server'], 'cpu' => $c['cpu'] ?? 0, 'memUsed' => $c['memUsed'] ?? 0, 'diskBytes' => $c['diskBytes'] ?? 0, 'net' => $c['net'] ?? 0],
            ];
        }, $top));
    }
}
