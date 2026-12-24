<?php

namespace App\Mcp\Tools;

use Laravel\Mcp\Server\Tools\Annotations\IsReadOnly;

#[IsReadOnly]
class ListWorkers extends RestActionTool
{
    protected string $name = 'list_workers';

    protected string $description = 'List the Go worker nodes of this Coolify instance with their pools and running jobs, and the sizes of the Go queues. Only instance admins with a root-team token. Requires read ability.';

    /**
     * No other token can use the tool. The REST route checks the same.
     */
    public function shouldRegister(): bool
    {
        $user = request()->user();
        $teamId = $user?->currentAccessToken()?->team_id;

        return parent::shouldRegister() && $teamId !== null && (int) $teamId === 0 && $user->isInstanceAdmin();
    }

    protected function actions(): array
    {
        return [
            'list' => ['method' => 'GET', 'path' => 'workers', 'ability' => 'read', 'description' => 'worker nodes and Go queues'],
        ];
    }

    protected function pathParams(): array
    {
        return [];
    }
}
