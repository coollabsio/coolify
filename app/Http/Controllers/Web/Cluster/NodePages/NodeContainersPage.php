<?php

namespace App\Http\Controllers\Web\Cluster\NodePages;

use App\Models\Node;
use App\Models\NodeContainer;
use App\Support\NodeOrphanVolumes;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;

/**
 * The "Containers" page of a cluster server (the `containers` section of Livewire\Node\Show).
 */
class NodeContainersPage extends NodePage
{
    public static function routeName(): string
    {
        return 'node.containers';
    }

    public static function component(): string
    {
        return 'Node/Containers';
    }

    public function props(Node $node, Request $request): array
    {
        return [
            'containers' => fn () => $node->containers()->get()->sortBy('name')->values()->map(fn (NodeContainer $container): array => [
                'uuid' => $container->uuid,
                'name' => $container->name,
                'runtimeId' => str($container->runtime_id)->limit(20)->toString(),
                'image' => $container->image,
                'state' => str($container->state)->title()->toString(),
                'stateType' => $container->state === 'running' ? 'success' : 'warning',
                'ownership' => str($container->management_state->value)->title()->toString(),
                'ownershipType' => match ($container->management_state->value) {
                    'managed' => 'success',
                    'unrecognized' => 'warning',
                    default => 'neutral',
                },
            ])->all(),
            'orphanVolumes' => fn () => NodeOrphanVolumes::for($node),
            'refreshUrl' => route('node.containers.refresh', ['node_uuid' => $node->uuid], absolute: false),
        ];
    }

    public static function routes(): void
    {
        Route::post('/actions/containers/refresh', [self::class, 'refresh'])->name('node.containers.refresh');
    }

    /** Livewire\Node\Show::refreshContainers(). */
    public function refresh(Request $request, string $node_uuid): JsonResponse
    {
        $node = $this->findNode($request, $node_uuid);

        return $this->answer(fn (): array => $this->actions($request, $node)->refreshContainers());
    }
}
