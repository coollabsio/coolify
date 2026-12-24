<?php

namespace App\Http\Controllers\Web\Cluster\NodePages;

use App\Models\Node;
use App\Support\NodeActivityList;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;

/**
 * The "Activity" page of a cluster server (Livewire\Node\Activity).
 */
class NodeActivityPage extends NodePage
{
    public static function routeName(): string
    {
        return 'node.activity';
    }

    public static function component(): string
    {
        return 'Node/Activity';
    }

    public function title(Node $node): string
    {
        return 'Activity | '.Str::limit($node->name, 24).' | Coolify';
    }

    public function props(Node $node, Request $request): array
    {
        abort_unless(nodesEnabled(), 404);

        return [
            'canUpdate' => $request->user()->can('update', $node),
            'activity' => fn () => self::page(new NodeActivityList($node), 1),
            'urls' => [
                'list' => route('node.activity.list', ['node_uuid' => $node->uuid], absolute: false),
                'retry' => route('node.activity.retry', ['node_uuid' => $node->uuid], absolute: false),
            ],
        ];
    }

    public static function routes(): void
    {
        Route::get('/activity/list', [self::class, 'list'])->name('node.activity.list');
        Route::post('/activity/retry', [self::class, 'retry'])->name('node.activity.retry');
    }

    /** One page with the filters, like Livewire\Node\Activity::render(). */
    public function list(Request $request, string $node_uuid): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $node = $this->findNode($request, $node_uuid);
        $input = $request->validate([
            'page' => ['integer', 'min:1'],
            'statuses' => ['array'],
            'statuses.*' => ['string', Rule::in(array_keys(NodeActivityList::STATUS_FILTERS))],
            'applications' => ['array', 'max:500'],
            'applications.*' => ['string', 'max:255'],
        ]);
        // The list reads only applications of the team of the server, so an unknown uuid matches nothing.
        $list = new NodeActivityList($node, array_values($input['statuses'] ?? []), array_values($input['applications'] ?? []));

        return response()->json(self::page($list, (int) ($input['page'] ?? 1)));
    }

    /** Livewire\Node\Activity::retryOperation(). */
    public function retry(Request $request, string $node_uuid): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $node = $this->findNode($request, $node_uuid);
        $input = $request->validate(['operation' => ['required', 'string', 'max:255']]);

        return $this->answer(function () use ($node, $request, $input): array {
            (new NodeActivityList($node))->retry($input['operation'], $request->user());

            return ['success', 'Operation recovery queued.'];
        });
    }

    /** @return array<string, mixed> */
    private static function page(NodeActivityList $list, int $page): array
    {
        $activity = $list->page($page);

        return [...$activity, 'rows' => array_map(fn (array $row): array => [
            ...$row,
            'createdAt' => $row['createdAt']->toIso8601String(),
            'created' => $row['createdAt']->diffForHumans(),
        ], $activity['rows'])];
    }
}
