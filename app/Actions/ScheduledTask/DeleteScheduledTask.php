<?php

namespace App\Actions\ScheduledTask;

use App\Models\Application;
use App\Models\NodeWorkload;
use App\Models\ScheduledTask;
use App\Models\Service;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes a scheduled task and records `ui.scheduled_task.deleted`. Used by Livewire
 * Project\Shared\ScheduledTask\Show and the Svelte section (Sections\ScheduledTasksSection).
 * The caller authorizes `delete` on the resource and the task.
 */
class DeleteScheduledTask
{
    use AsAction;

    public function handle(Application|Service|NodeWorkload $resource, ScheduledTask $task): void
    {
        $task->delete();
        auditLog('ui.scheduled_task.deleted', UpdateScheduledTask::auditContext($resource, $task));
    }
}
