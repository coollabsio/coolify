<?php

namespace App\Mcp\Tools;

use App\Mcp\Concerns\OnlyInstanceAdmins;
use Laravel\Mcp\Server\Tools\Annotations\IsReadOnly;

#[IsReadOnly]
class ListWorkers extends RestActionTool
{
    use OnlyInstanceAdmins;

    protected string $name = 'list_workers';

    protected string $description = 'List the Go worker nodes of this Coolify instance with their pools and running jobs, the sizes of the Go queues, the next 50 queued and delayed jobs of each queue, and the recurring schedule of the Go scheduler. Only instance admins with a root-team token. Requires read ability.';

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
