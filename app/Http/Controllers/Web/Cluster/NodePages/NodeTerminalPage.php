<?php

namespace App\Http\Controllers\Web\Cluster\NodePages;

use App\Actions\Terminal\IssueTerminalSession;
use App\Http\Controllers\Web\Terminal\ContainerTerminalController;
use App\Models\Node;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Str;
use RuntimeException;
use Throwable;

/**
 * The "Terminal" page of a cluster server (Livewire\Project\Shared\ExecuteContainerCommand of the type `node`). The
 * routes have the can.access.terminal middleware.
 */
class NodeTerminalPage extends NodePage
{
    public static function routeName(): string
    {
        return 'node.command';
    }

    public static function component(): string
    {
        return 'Node/Terminal';
    }

    public function title(Node $node): string
    {
        return Str::limit($node->name, 10).' > Terminal | Coolify';
    }

    public function props(Node $node, Request $request): array
    {
        abort_unless(nodesEnabled(), 404);

        return [
            'terminal' => [
                'config' => ContainerTerminalController::config(),
                'serverName' => $node->name,
                'available' => $node->is_reachable && $node->is_usable,
                'urls' => [
                    'connect' => route('node.terminal.connect', ['node_uuid' => $node->uuid], absolute: false),
                    'keepAlive' => route('terminal.auth', absolute: false),
                ],
            ],
        ];
    }

    public static function routes(): void
    {
        Route::post('/terminal/connect', [self::class, 'connect'])->name('node.terminal.connect')->middleware('can.access.terminal');
    }

    /** ExecuteContainerCommand::connectToServer(), then Terminal::sendTerminalCommand() with the target type `node`. */
    public function connect(Request $request, string $node_uuid): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $node = $this->findNode($request, $node_uuid);
        try {
            $this->authorize('canAccessTerminal');
            if (! $node->is_reachable || ! $node->is_usable) {
                throw new RuntimeException('Server is not ready.');
            }

            return ContainerTerminalController::issue($request, false, $node->name, $node->uuid, null, 'node');
        } catch (Throwable $exception) {
            return response()->json(['token' => null, 'error' => IssueTerminalSession::sessionFailureMessage($exception), 'target' => false, 'mode' => null, 'hasShell' => null, 'attachAvailable' => null]);
        }
    }
}
