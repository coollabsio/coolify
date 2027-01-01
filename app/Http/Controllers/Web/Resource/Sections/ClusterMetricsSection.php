<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Server\LoadServerMetrics;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\Node;
use App\Models\NodeWorkload;
use App\Support\ClusterMetrics;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\Rule;

/**
 * Metrics of a cluster application or cluster database (Livewire Project\ClusterApplication\Metrics):
 * components/resource/sections/ClusterMetrics.svelte. `?node=` selects the replica. The charts read their series from
 * data(), outside the project prefix so that the polls do not switch the session team.
 */
class ClusterMetricsSection extends Controller implements ResourceSection
{
    use ToastsHandledErrors;

    public static function routeNames(): array
    {
        return ['project.cluster-application.metrics'];
    }

    public static function component(): string
    {
        return 'ClusterMetrics';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        $options = ClusterMetrics::placementOptions($resource);
        $selected = collect($options)->firstWhere('value', $request->query('node')) ?? $options[0] ?? null;
        /** @var Node|null $node */
        $node = $selected['node'] ?? null;

        return [
            // The @if branches of metrics.blade.php.
            'state' => match (true) {
                $node === null => 'unplaced',
                ! $node->isMetricsEnabled() => 'disabled',
                default => 'running',
            },
            'placement' => $selected['value'] ?? '',
            'placementOptions' => array_map(fn (array $option): array => ['value' => $option['value'], 'label' => $option['label']], $options),
            'urls' => [
                'page' => route('project.cluster-application.metrics', $request->route()->parameters(), absolute: false),
                'serverMetrics' => $node === null ? null : route('node.metrics', ['node_uuid' => $node->uuid], absolute: false),
                'data' => route('resource.cluster-metrics', ['uuid' => $resource->uuid], absolute: false),
            ],
        ];
    }

    public static function readRoutes(): void
    {
        Route::get('resources/cluster-metrics/{uuid}', [self::class, 'data'])->name('resource.cluster-metrics')->middleware('nodes.enabled');
    }

    /**
     * Livewire Metrics::loadData() (also pollData() and setInterval()).
     */
    public function data(Request $request, string $uuid): JsonResponse
    {
        /** @var NodeWorkload $workload */
        $workload = ConfigurationResource::fromUuid('cluster-application', $uuid, $request->user())->resource;
        $this->authorize('view', $workload);
        $input = $request->validate([
            'placement' => ['required', 'string', 'max:255'],
            'interval' => ['required', 'integer', Rule::in(LoadServerMetrics::INTERVALS)],
        ]);
        $interval = (int) $input['interval'];
        // Livewire pollData(): one read per refresh period with one second of slack, per user, replica, and range.
        $key = 'metrics-poll:'.$request->user()->id.':cluster:'.$workload->uuid.':'.$input['placement'].':'.$interval;
        if (RateLimiter::attempt($key, 1, fn () => true, ($interval <= 60 ? 5 : 60) - 1) === false) {
            return response()->json(['throttled' => true, 'retryAfter' => max(1, RateLimiter::availableIn($key))]);
        }

        try {
            $metrics = ClusterMetrics::load($workload, $input['placement'], $interval);
        } catch (\Throwable $e) {
            return response()->json(['message' => $this->handledErrorMessage($e)], 422);
        }

        return response()->json($metrics === null ? [] : ['cpu' => $metrics['cpu'], 'memory' => $metrics['memory']]);
    }
}
