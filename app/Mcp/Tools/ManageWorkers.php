<?php

namespace App\Mcp\Tools;

use App\Mcp\Concerns\OnlyInstanceAdmins;
use Laravel\Mcp\Server\Tools\Annotations\IsReadOnly;

#[IsReadOnly(false)]
class ManageWorkers extends RestActionTool
{
    use OnlyInstanceAdmins;

    protected string $name = 'manage_workers';

    protected string $description = 'Pause or continue a Go worker of this Coolify instance, for example before a restart of its node. list_workers shows the hosts, the state and the running jobs: a worker is safe to restart when it is paused and has no running jobs. Only instance admins with a root-team token. Requires write ability.';

    protected function actions(): array
    {
        return [
            'pause' => ['method' => 'POST', 'path' => 'workers/{host}/pause', 'ability' => 'write', 'description' => 'the worker finishes its running jobs and takes no new one; when no other worker runs, all jobs wait'],
            'continue' => ['method' => 'POST', 'path' => 'workers/{host}/continue', 'ability' => 'write', 'description' => 'the worker takes new jobs again'],
        ];
    }

    protected function pathParams(): array
    {
        return ['host' => 'Host of the worker, from list_workers.'];
    }
}
