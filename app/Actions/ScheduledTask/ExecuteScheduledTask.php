<?php

namespace App\Actions\ScheduledTask;

use App\Jobs\ScheduledTaskJob;
use App\Models\Application;
use App\Models\NodeWorkload;
use App\Models\ScheduledTask;
use App\Models\Service;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Queues one run of a scheduled task now and records `ui.scheduled_task.executed`. Used by Livewire
 * Project\Shared\ScheduledTask\Show and the Svelte section (Sections\ScheduledTasksSection).
 * The caller authorizes `update` on the resource and the task.
 */
class ExecuteScheduledTask
{
    use AsAction;

    public function handle(Application|Service|NodeWorkload $resource, ScheduledTask $task): void
    {
        ScheduledTaskJob::dispatch($task);
        auditLog('ui.scheduled_task.executed', [
            'team_id' => $resource->team()?->id,
            'resource_uuid' => $resource->uuid,
            'resource_name' => $resource->name,
            'scheduled_task_uuid' => $task->uuid,
            'scheduled_task_name' => $task->name,
        ]);
    }
}
