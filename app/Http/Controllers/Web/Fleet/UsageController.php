<?php

namespace App\Http\Controllers\Web\Fleet;

use App\Http\Controllers\Controller;
use App\Models\Server;
use App\Services\Dashboard\DashboardTabs;
use App\Services\Dashboard\FleetUsageRows;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the Usage tab of the dashboard (Livewire\Fleet\Usage). Like the Livewire page, it
 * needs access to the whole session team. show() reads only the database and the last Sentinel report; the page then
 * calls live() once (wire:init="loadLive"), which also reads over SSH the servers whose Sentinel does not send its
 * usage. The page has every row of the team and filters them itself, so a filter change reads no server again.
 */
class UsageController extends Controller
{
    public function show(Request $request): Response
    {
        $team = currentTeam();
        FleetUsageRows::authorize($request->user(), $team);
        $search = $request->query('search');

        return Inertia::render('Fleet/Usage', [
            'title' => 'Usage | Coolify',
            'dashboardTabs' => DashboardTabs::for($request->user(), $team),
            'filters' => [
                'search' => is_string($search) ? $search : '',
                'statuses' => FleetUsageRows::statuses($request->query('statuses', [])),
            ],
            'statusOptions' => collect(FleetUsageRows::STATUSES)
                ->map(fn (string $label, string $value): array => ['value' => $value, 'label' => $label])
                ->values()
                ->all(),
            'usage' => $this->state($request, [], false),
            'urls' => ['live' => route('usage.live', absolute: false)],
        ]);
    }

    /** loadLive() of the Livewire page: the rows with the values read over SSH now. */
    public function live(Request $request): JsonResponse
    {
        FleetUsageRows::authorize($request->user(), currentTeam());

        return response()->json($this->state($request, FleetUsageRows::readLive(), true));
    }

    /**
     * @param  array<string, array{summary: ?array<string, mixed>, hostUsage: ?array<string, mixed>, at: int}>  $live
     * @return array{hasServers: bool, rows: list<array<string, mixed>>}
     */
    private function state(Request $request, array $live, bool $liveLoaded): array
    {
        $data = FleetUsageRows::rows($request->user(), '', [], $live, $liveLoaded);

        return [
            'hasServers' => $data['hasServers'],
            'rows' => $data['rows']->map(fn (array $row): array => $this->present($row))->all(),
        ];
    }

    /**
     * The values that livewire/fleet/usage.blade.php prints for one row.
     *
     * @param  array<string, mixed>  $row  A row of FleetUsageRows::rows().
     * @return array<string, mixed>
     */
    private function present(array $row): array
    {
        /** @var Server $server */
        $server = $row['server'];
        $summary = $row['summary'];
        $hostUsage = $row['hostUsage'];
        $memPercent = ($summary['memTotal'] ?? 0) > 0 ? $summary['memUsed'] / $summary['memTotal'] * 100 : null;
        $cpuCount = $hostUsage['cpuCount'] ?? null;
        $load15 = $summary['load15'] ?? null;
        $loadOver = $load15 !== null && $cpuCount !== null && $load15 > $cpuCount;
        /** @var ?Carbon $diskAt */
        $diskAt = $row['diskAt'];
        $metric = fn (?float $value, ?float $peak, ?string $detail, ?string $tooltip): array => [
            'value' => $value,
            'peak' => $peak,
            'text' => $value === null ? null : round($value).'%',
            'detail' => $detail,
            'tooltip' => $tooltip,
        ];

        return [
            'uuid' => $server->uuid,
            'name' => $server->name,
            'ip' => (string) $server->ip,
            'status' => $row['status'],
            'href' => route('server.show', ['server_uuid' => $server->uuid], absolute: false),
            'state' => [
                'type' => $row['state']['type'],
                'label' => $row['state']['label'],
                'connected' => (bool) $row['state']['connected'],
            ],
            'metrics' => $row['metrics'],
            'pending' => $row['pending'],
            'cpu' => $metric(
                isset($hostUsage['cpuAvg']) ? (float) $hostUsage['cpuAvg'] : null,
                isset($hostUsage['cpuMax']) ? (float) $hostUsage['cpuMax'] : null,
                isset($hostUsage['cpuMax']) ? '1 h avg · peak '.round($hostUsage['cpuMax']).'%' : '1 h avg',
                $row['hostUsageSource'],
            ),
            'memory' => $metric(
                $memPercent === null ? null : (float) $memPercent,
                isset($hostUsage['memMax']) ? (float) $hostUsage['memMax'] : null,
                isset($hostUsage['memMax']) ? '1 h peak '.round($hostUsage['memMax']).'%' : null,
                $memPercent === null ? null : formatBytes($summary['memUsed']).' / '.formatBytes($summary['memTotal']).' · '.$row['summarySource'],
            ),
            'disk' => $row['diskPercent'] === null ? null : [
                'percent' => (float) $row['diskPercent'],
                'text' => round($row['diskPercent']).'%',
                'threshold' => $row['threshold'],
                'tooltip' => $diskAt ? 'As of '.$diskAt->diffForHumans() : $row['summarySource'],
                'detail' => 'Alert at '.$row['threshold'].'%'.($diskAt ? ' · '.$diskAt->diffForHumans() : ''),
            ],
            'load' => $load15 === null ? null : [
                'text' => number_format($load15, 2).($cpuCount !== null ? ' / '.$cpuCount.' '.str('core')->plural($cpuCount) : ''),
                'over' => $loadOver,
                'tooltip' => 'Load average of the last 15 minutes'.($loadOver ? ', higher than the CPU count' : ''),
            ],
            'action' => match (true) {
                $row['metrics'] => ['label' => 'Metrics', 'href' => route('metrics', ['server' => $server->uuid], absolute: false)],
                $row['canEnableMetrics'] => ['label' => 'Turn on metrics', 'href' => route('server.sentinel', ['server_uuid' => $server->uuid], absolute: false)],
                default => null,
            },
        ];
    }
}
