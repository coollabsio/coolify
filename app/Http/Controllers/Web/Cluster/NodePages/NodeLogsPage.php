<?php

namespace App\Http\Controllers\Web\Cluster\NodePages;

use App\Actions\Sentinel\FetchNodeLogs;
use App\Models\Node;
use App\Support\NodeServiceLogs;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Str;

/**
 * The "Logs" page of a cluster server (Livewire\Node\Logs). Only a user who manages Sentinel reads the logs.
 */
class NodeLogsPage extends NodePage
{
    public static function routeName(): string
    {
        return 'node.logs';
    }

    public static function component(): string
    {
        return 'Node/Logs';
    }

    public function title(Node $node): string
    {
        return 'Logs | '.Str::limit($node->name, 24).' | Coolify';
    }

    public function props(Node $node, Request $request): array
    {
        abort_unless(nodesEnabled(), 404);
        $this->authorize('manageSentinel', $node);

        return [
            'sources' => self::options(FetchNodeLogs::SOURCES),
            'levels' => self::options(NodeServiceLogs::LEVEL_FILTERS),
            'limits' => array_map(fn (int $limit): array => ['value' => $limit, 'label' => $limit.' events'], NodeServiceLogs::LIMITS),
            'initial' => [
                'source' => 'sentinel',
                'limit' => FetchNodeLogs::DEFAULT_LIMIT,
                'logs' => NodeServiceLogs::read($node, 'sentinel', FetchNodeLogs::DEFAULT_LIMIT),
            ],
            'eventsUrl' => route('node.logs.events', ['node_uuid' => $node->uuid], absolute: false),
        ];
    }

    public static function routes(): void
    {
        Route::get('/logs/events', [self::class, 'events'])->name('node.logs.events');
    }

    /** Livewire\Node\Logs::loadLogs(). */
    public function events(Request $request, string $node_uuid): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $node = $this->findNode($request, $node_uuid);
        $this->authorize('manageSentinel', $node);
        $input = $request->validate(NodeServiceLogs::rules());

        return response()->json(NodeServiceLogs::read($node, $input['source'], (int) $input['limit']));
    }

    /**
     * @param  array<string, string>  $labels
     * @return list<array{value: string, label: string}>
     */
    private static function options(array $labels): array
    {
        return array_map(fn (string $value, string $label): array => ['value' => $value, 'label' => $label], array_keys($labels), $labels);
    }
}
