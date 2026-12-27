<?php

namespace App\Mcp\Tools;

use App\Mcp\Concerns\OnlyInstanceAdmins;
use Laravel\Mcp\Server\Tools\Annotations\IsDestructive;
use Laravel\Mcp\Server\Tools\Annotations\IsReadOnly;

#[IsReadOnly(false)]
#[IsDestructive]
class ManageFailedJobs extends RestActionTool
{
    use OnlyInstanceAdmins;

    protected string $name = 'manage_failed_jobs';

    protected string $description = 'List the background jobs of this Coolify instance that failed, show one with its full error, run one again, or delete one. Only instance admins with a root-team token. Requires read ability for list and get (the full error only with read:sensitive), write ability for retry, delete ability for delete.';

    protected function actions(): array
    {
        return [
            'list' => ['method' => 'GET', 'path' => 'workers/failed-jobs', 'ability' => 'read', 'description' => 'the newest 100 failed jobs with their class, error and time'],
            'get' => ['method' => 'GET', 'path' => 'workers/failed-jobs/{uuid}', 'ability' => 'read', 'description' => 'one failed job with its queue and tags, and its full error with stack trace (only with read:sensitive)'],
            'retry' => ['method' => 'POST', 'path' => 'workers/failed-jobs/{uuid}/retry', 'ability' => 'write', 'description' => 'queue the job again'],
            'delete' => ['method' => 'DELETE', 'path' => 'workers/failed-jobs/{uuid}', 'ability' => 'delete', 'confirm' => true, 'description' => 'remove the job from the list; it does not run again'],
        ];
    }

    protected function pathParams(): array
    {
        return ['uuid' => 'Failed job UUID, for get, retry and delete.'];
    }
}
