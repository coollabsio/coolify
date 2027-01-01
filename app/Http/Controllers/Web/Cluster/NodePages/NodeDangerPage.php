<?php

namespace App\Http\Controllers\Web\Cluster\NodePages;

use App\Actions\Node\DeleteNode;
use App\Models\Node;
use DomainException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;

/**
 * The "Danger Zone" page of a cluster server (the `danger` section of Livewire\Node\Show).
 */
class NodeDangerPage extends NodePage
{
    public static function routeName(): string
    {
        return 'node.danger';
    }

    public static function component(): string
    {
        return 'Node/Danger';
    }

    public function props(Node $node, Request $request): array
    {
        $canDelete = $request->user()->can('delete', $node);

        return [
            'canDelete' => $canDelete,
            // The page is empty for a user who cannot delete the server.
            'volumeData' => $canDelete ? DeleteNode::dataOn($node) : ['volumes' => 0, 'copies' => 0],
            'deleteUrl' => route('node.danger.destroy', ['node_uuid' => $node->uuid], absolute: false),
        ];
    }

    public static function routes(): void
    {
        Route::delete('/danger', [self::class, 'destroy'])->name('node.danger.destroy');
    }

    /**
     * Livewire\Node\Show::deleteNode(), and forceDeleteNode() with `force`. Answers in the contract of
     * components/ui/ModalConfirmation.svelte, like ServerDangerController::destroy().
     */
    public function destroy(Request $request, string $node_uuid): JsonResponse
    {
        $node = $this->findNode($request, $node_uuid);
        $this->authorize('delete', $node);
        $request->validate(['force' => ['sometimes', 'boolean']]);
        ensurePasswordConfirmation($request->input('password'));

        try {
            DeleteNode::run($node, $request->user(), $request->boolean('force'));
        } catch (DomainException $exception) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($exception->getMessage())]]);
        }

        return response()->json(['redirect' => route('server.index', absolute: false)]);
    }
}
