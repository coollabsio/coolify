<?php

namespace App\Http\Controllers\Web\Fleet;

use App\Actions\Traffic\LoadTrafficAnalytics;
use App\Http\Controllers\Controller;
use App\Models\Server;
use App\Support\TrafficAnalyticsProps;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the Analytics page (Livewire\Analytics). Like the Livewire page, any user with
 * team-wide access opens it (route middleware access.team-wide) for the current team, and the traffic of each
 * server needs `viewTrafficAnalytics` (LoadTrafficAnalytics). The state loads as a deferred prop when Sentinel data must load (the
 * Livewire page is lazy); filter changes and live refresh read data() as JSON.
 */
class AnalyticsController extends Controller
{
    public function show(Request $request): Response
    {
        // Without a server that collects traffic, the state needs no Sentinel request, so it loads eagerly.
        $collects = LoadTrafficAnalytics::make()->scope(null, '')['servers']->isNotEmpty();

        return Inertia::render('Fleet/Analytics', [
            'title' => 'Analytics | Coolify',
            'dataUrl' => route('analytics.data', absolute: false),
            'analytics' => $collects ? Inertia::defer(fn (): array => self::state($request, null)) : self::state($request, null),
        ]);
    }

    /**
     * The state of the filters in the query (range, server, app). `scoped` is the server of a server Analytics page
     * (Livewire\Analytics with scopedServerUuid), which also needs `view` on that server.
     */
    public function data(Request $request): JsonResponse
    {
        $request->validate([
            'range' => ['nullable', 'string', 'max:10'],
            'server' => ['nullable', 'string', 'max:255'],
            'app' => ['nullable', 'string', 'max:255'],
            'scoped' => ['nullable', 'string', 'max:255'],
        ]);
        $scoped = $request->filled('scoped') ? (string) $request->query('scoped') : null;
        if ($scoped !== null) {
            $server = Server::ownedByCurrentTeam()->whereUuid($scoped)->firstOrFail();
            Gate::authorize('view', $server);
        }

        return response()->json(self::state($request, $scoped));
    }

    /**
     * The props of components/analytics/TrafficAnalytics.svelte for the filters of the request (the #[Url]
     * properties of the Livewire component), for the current team.
     *
     * @return array<string, mixed>
     */
    public static function state(Request $request, ?string $scopedServerUuid): array
    {
        $range = (string) $request->query('range', '24h');
        $range = in_array($range, LoadTrafficAnalytics::RANGES, true) ? $range : '24h';
        $traffic = LoadTrafficAnalytics::make();

        $scope = $traffic->scope($scopedServerUuid, (string) $request->query('server', ''));
        $serverUuid = $scope['serverUuid'];
        $options = $traffic->appOptions($scope['servers'], $serverUuid);
        $appUuid = (string) $request->query('app', '');
        if ($appUuid !== '' && ! array_key_exists($appUuid, $options['appOptions'])) {
            $appUuid = '';
        }

        $data = null;
        $result = $traffic->handle($scope['servers'], $scopedServerUuid, $serverUuid, $appUuid, $range);
        if ($result !== null && $result['data'] !== null) {
            $data = TrafficAnalyticsProps::make(
                $result['data'],
                $result['ipMode'],
                $traffic->chartPayload($result['data']['series'], $result['data']['breakdowns'], $range),
            );
        }
        $eligible = $scope['eligibleDisabledServers'];

        return [
            'chartId' => $scopedServerUuid === null ? 'global-analytics' : 'server-analytics-'.$serverUuid,
            'range' => $range,
            'serverUuid' => $serverUuid,
            'appUuid' => $appUuid,
            'hasServers' => $scope['servers']->isNotEmpty(),
            'serverOptions' => collect($scope['serverOptions'])->map(fn (string $name, string $uuid): array => ['value' => $uuid, 'label' => $name])->values()->all(),
            'appOptions' => $options['appGroupedOptions'],
            'nudge' => $eligible === [] ? null : [
                'key' => $scope['nudgeKey'],
                'count' => count($eligible),
                'name' => count($eligible) === 1 ? Str::limit($eligible[0]['name'], 16) : null,
                'url' => count($eligible) === 1
                    ? route('server.analytics', ['server_uuid' => $eligible[0]['uuid']], absolute: false)
                    : route('server.index', absolute: false),
            ],
            'serverIndexUrl' => route('server.index', absolute: false),
            'data' => $data,
        ];
    }
}
