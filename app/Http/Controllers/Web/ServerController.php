<?php

namespace App\Http\Controllers\Web;

use App\Actions\Server\BuildServerListRows;
use App\Actions\Server\LoadDashboardMetrics;
use App\Http\Controllers\Controller;
use App\Models\Server;
use App\Support\RemembersCanvasView;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Response as HttpResponse;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the server list (Livewire\Server\Index) and of the small CPU and memory chart
 * of its cards (Livewire\Dashboard\ServerMetricsChart).
 */
class ServerController extends Controller
{
    use RemembersCanvasView;

    public function index(): Response|RedirectResponse
    {
        if ($this->prefersCanvasView('servers')) {
            return redirect()->route('server.canvas.index');
        }

        $servers = Server::ownedByCurrentTeamCached();
        $rows = BuildServerListRows::run($servers, absoluteUrls: false);
        $metricsEnabled = $servers->mapWithKeys(fn (Server $server): array => [$server->uuid => $server->isMetricsEnabled()]);

        return Inertia::render('Server/Index', [
            'title' => 'Servers | Coolify',
            'servers' => $rows->map(fn (array $row): array => [
                ...$row,
                'addressUrl' => route('server.address', ['uuid' => $row['uuid']], absolute: false),
                'metricsUrl' => $metricsEnabled[$row['uuid']] ? route('server.dashboard-metrics', ['uuid' => $row['uuid']], absolute: false) : null,
            ])->values(),
            'showPatches' => $rows->pluck('patchStatus')->filter()->isNotEmpty(),
            'viewMode' => $this->listView('servers', 'table'),
            'canCreate' => Gate::allows('createAnyResource'),
            'urls' => [
                'create' => route('server.create', absolute: false),
                'list' => route('server.index', absolute: false),
                'canvas' => route('server.canvas.index', absolute: false),
                'saveView' => route('shell.list-view', ['page' => 'servers'], absolute: false),
            ],
        ]);
    }

    /**
     * Livewire: Server\Index::loadServerAddress(). The list loads one address on reveal or copy, so the page
     * never puts the addresses in its props.
     */
    public function address(string $uuid): JsonResponse
    {
        $server = Server::whereTeamId(currentTeam()->id)->where('uuid', $uuid)->firstOrFail(['id', 'team_id', 'ip']);
        $this->authorize('view', $server);

        return response()->json(['address' => $server->ip]);
    }

    /**
     * Livewire: ServerMetricsChart::loadData(). 204 when there is nothing new, so the chart keeps its data.
     */
    public function dashboardMetrics(string $uuid): JsonResponse|HttpResponse
    {
        $server = Server::ownedByCurrentTeam()->where('uuid', $uuid)->firstOrFail();
        $this->authorize('view', $server);

        $metrics = LoadDashboardMetrics::run($server);

        return $metrics === null ? response()->noContent() : response()->json($metrics);
    }
}
