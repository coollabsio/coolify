<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Http\Controllers\Web\Terminal\ContainerTerminalController;
use App\Models\NodeStack;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;

/**
 * Terminal of a cluster application, cluster database, or cluster stack (Livewire Project\Shared\ExecuteContainerCommand):
 * components/resource/sections/ClusterTerminal.svelte. The container list and the session start are the endpoints of
 * ContainerTerminalController. The page routes have the can.access.terminal middleware.
 */
class ClusterTerminalSection implements ResourceSection
{
    public static function routeNames(): array
    {
        return ['project.cluster-application.terminal', 'project.cluster-stack.terminal'];
    }

    public static function component(): string
    {
        return 'ClusterTerminal';
    }

    public static function props(Model $resource, Request $request): array
    {
        abort_unless(nodesEnabled(), 404);
        $parameters = ['type' => $resource instanceof NodeStack ? 'cluster-stack' : 'cluster-application', 'uuid' => $resource->uuid];

        return ['terminal' => [
            'config' => ContainerTerminalController::config(),
            'urls' => [
                'containers' => route('terminal.container.containers', $parameters, absolute: false),
                'connect' => route('terminal.container.connect', $parameters, absolute: false),
                'keepAlive' => route('terminal.auth', absolute: false),
            ],
        ]];
    }
}
