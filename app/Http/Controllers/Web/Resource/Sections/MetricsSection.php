<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Server\LoadServerMetrics;
use App\Actions\Shared\LoadResourceMetrics;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Support\ResourceMetricsContainers;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Validation\Rule;

/**
 * The Metrics section (Livewire Project\Shared\Metrics) of applications and databases:
 * components/resource/sections/Metrics.svelte. The charts read their series from data() (route
 * resource.insights.metrics, outside the resource prefix so that SwitchToResourceTeam does not switch on each poll).
 */
class MetricsSection extends Controller implements ResourceSection
{
    use ToastsHandledErrors;

    public static function routeNames(): array
    {
        return ['project.application.metrics', 'project.database.metrics'];
    }

    public static function component(): string
    {
        return 'Metrics';
    }

    public static function props(Model $resource, Request $request): array
    {
        $type = str($request->route()->getName())->after('project.')->before('.')->value();
        $server = $resource->destination->server;

        return [
            // The @if branches of metrics.blade.php.
            'state' => match (true) {
                ! $server->isMetricsEnabled() => 'disabled',
                ! ResourceMetricsContainers::isRunning($resource) => 'stopped',
                default => 'running',
            },
            'urls' => [
                'serverMetrics' => route('server.metrics', ['server_uuid' => $server->uuid], absolute: false),
                'data' => route('resource.insights.metrics', ['type' => $type, 'uuid' => $resource->uuid], absolute: false),
            ],
        ];
    }

    /**
     * Livewire Metrics::loadData() (also pollData() and setInterval()).
     */
    public function data(Request $request, string $type, string $uuid): JsonResponse
    {
        abort_unless(in_array($type, ['application', 'database'], true), 404);
        $resource = ConfigurationResource::fromUuid($type, $uuid, $request->user())->resource;
        $this->authorize('view', $resource);
        $validated = $request->validate([
            'interval' => ['required', 'integer', Rule::in(LoadServerMetrics::INTERVALS)],
            'container' => ['nullable', 'string', 'max:255'],
        ]);

        $interval = (int) $validated['interval'];
        $requested = $validated['container'] ?? null;
        // Livewire pollData(): one read per refresh period (5 s up to one hour, else 60 s) with one second of slack, per
        // user, target, and range. A throttled read answers without data, so the charts keep the data that they show.
        $seconds = $interval <= 60 ? 5 : 60;
        $key = 'metrics-poll:'.$request->user()->id.':'.$type.':'.$resource->uuid.':'.$interval;
        if (RateLimiter::attempt($key, 1, fn () => true, $seconds - 1) === false) {
            return response()->json(['throttled' => true, 'retryAfter' => max(1, RateLimiter::availableIn($key))]);
        }

        try {
            if (! ResourceMetricsContainers::isDockerCompose($resource)) {
                return response()->json(LoadResourceMetrics::run($resource, $interval));
            }
            // Livewire loadData() of a Compose application: only a running container of the application, else no
            // series (the charts keep what they show until the containers are back).
            if (! ResourceMetricsContainers::isRunning($resource)) {
                return response()->json(['containers' => [], 'container' => null]);
            }
            $containers = ResourceMetricsContainers::running($resource);
            $container = ResourceMetricsContainers::choose($containers, $requested);
            $options = collect($containers)->map(fn (string $service, string $name): array => ['value' => $name, 'label' => $service])->values()->all();
            if ($container === null) {
                return response()->json(['containers' => $options, 'container' => null]);
            }

            return response()->json([...LoadResourceMetrics::run($resource, $interval, $container), 'containers' => $options, 'container' => $container]);
        } catch (\Throwable $e) {
            // Livewire handleError(): an error toast; the charts keep their data.
            return response()->json(['message' => $this->handledErrorMessage($e)], 422);
        }
    }
}
