<?php

namespace App\Http\Controllers\Web\Cluster\NodePages;

use App\Actions\Server\LoadServerMetrics;
use App\Models\Node;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\Rule;
use Throwable;

/**
 * The "Metrics" page of a cluster server (Livewire\Node\Metrics). The charts read their series from data().
 */
class NodeMetricsPage extends NodePage
{
    public static function routeName(): string
    {
        return 'node.metrics';
    }

    public static function component(): string
    {
        return 'Node/Metrics';
    }

    public function title(Node $node): string
    {
        return $node->name.' > Metrics | Coolify';
    }

    public function props(Node $node, Request $request): array
    {
        abort_unless(nodesEnabled(), 404);

        return [
            'canUpdate' => $request->user()->can('update', $node),
            'metricsEnabled' => $node->isMetricsEnabled(),
            'urls' => [
                'toggle' => route('node.metrics.toggle', ['node_uuid' => $node->uuid], absolute: false),
                'data' => route('node.metrics.data', ['node_uuid' => $node->uuid], absolute: false),
            ],
        ];
    }

    public static function routes(): void
    {
        Route::post('/metrics/toggle', [self::class, 'toggle'])->name('node.metrics.toggle');
        Route::get('/metrics/data', [self::class, 'data'])->name('node.metrics.data');
    }

    /** Livewire\Node\Metrics::toggleMetrics(). */
    public function toggle(Request $request, string $node_uuid): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $node = $this->findNode($request, $node_uuid);

        return $this->answer(fn (): array => $this->actions($request, $node)->toggleMetrics());
    }

    /**
     * Livewire\Node\Metrics::loadData() and pollData(), with the limit of ServerMetricsController::data(): one read per
     * refresh period (5 s up to one hour, else 60 s) with one second of slack, per user, server, and range.
     */
    public function data(Request $request, string $node_uuid): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $node = $this->findNode($request, $node_uuid);
        $interval = (int) $request->validate(['interval' => ['required', 'integer', Rule::in(LoadServerMetrics::INTERVALS)]])['interval'];
        abort_unless($node->isMetricsEnabled(), 422, 'Metrics are disabled on this server.');
        $seconds = $interval <= 60 ? 5 : 60;
        $key = 'metrics-poll:'.$request->user()->id.':node:'.$node->uuid.':'.$interval;
        if (RateLimiter::attempt($key, 1, fn () => true, $seconds - 1) === false) {
            return response()->json(['throttled' => true, 'retryAfter' => max(1, RateLimiter::availableIn($key))]);
        }

        try {
            return response()->json(LoadServerMetrics::run($node, $interval));
        } catch (Throwable $exception) {
            return response()->json(['message' => $this->handledErrorMessage($exception)], 422);
        }
    }
}
