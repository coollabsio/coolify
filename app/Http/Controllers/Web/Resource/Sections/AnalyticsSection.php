<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Traffic\LoadResourceTrafficAnalytics;
use App\Actions\Traffic\LoadTrafficAnalytics;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\Application;
use App\Models\Service;
use App\Services\TrafficResource;
use App\Support\TrafficAnalyticsProps;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;

/**
 * The Analytics section (Livewire Project\{Application,Service}\Analytics, ResourceTrafficAnalytics) of applications
 * and services: components/resource/sections/Analytics.svelte. Like the lazy Livewire component, the page renders the
 * skeleton and the client loads the traffic from data() (route resource.insights.analytics, outside the resource
 * prefix so that SwitchToResourceTeam does not switch on the live refresh).
 */
class AnalyticsSection extends Controller implements ResourceSection
{
    use ToastsHandledErrors;

    public static function routeNames(): array
    {
        return ['project.application.analytics', 'project.service.analytics'];
    }

    public static function component(): string
    {
        return 'Analytics';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var Application|Service $resource */
        // ResourceTrafficAnalytics::mount() and placeholder().
        abort_unless($request->user()?->can('view', $resource), 403);
        $type = $resource instanceof Service ? 'service' : 'application';
        $server = TrafficResource::for($resource)->server();

        return [
            'enabled' => (bool) $server?->isTrafficAnalyticsEnabled(),
            'chartId' => "{$type}-analytics",
            'urls' => [
                'server' => $server ? route('server.analytics', ['server_uuid' => $server->uuid], absolute: false) : null,
                'data' => route('resource.insights.analytics', ['type' => $type, 'uuid' => $resource->uuid], absolute: false),
            ],
        ];
    }

    /**
     * ResourceTrafficAnalytics::loadData() (also setRange() and the live refresh) as the props of the traffic cards
     * (App\Support\TrafficAnalyticsProps). `data` is null when the traffic could not be loaded (the "No analytics
     * data yet" state), with the handleError() text as `error`.
     */
    public function data(Request $request, string $type, string $uuid): JsonResponse
    {
        abort_unless(in_array($type, ['application', 'service'], true), 404);
        /** @var Application|Service $resource */
        $resource = ConfigurationResource::fromUuid($type, $uuid, $request->user())->resource;
        $this->authorize('view', $resource);
        $range = (string) $request->query('range', '24h');
        $range = in_array($range, ['24h', '7d', '30d'], true) ? $range : '24h';

        if (! TrafficResource::for($resource)->server()?->isTrafficAnalyticsEnabled()) {
            return response()->json(['range' => $range, 'data' => null, 'error' => null]);
        }

        try {
            $result = LoadResourceTrafficAnalytics::run($resource, $range);
        } catch (\Throwable $e) {
            return response()->json(['range' => $range, 'data' => null, 'error' => $this->handledErrorMessage($e)]);
        }

        $data = TrafficAnalyticsProps::make(
            [...$result, 'topHosts' => [], 'topApps' => []],
            $result['ipMode'],
            LoadTrafficAnalytics::make()->chartPayload($result['series'], $result['breakdowns'], $range),
        );

        return response()->json(['range' => $range, 'data' => $data, 'error' => null]);
    }
}
