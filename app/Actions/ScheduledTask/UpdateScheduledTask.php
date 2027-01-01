<?php

namespace App\Actions\ScheduledTask;

use App\Models\Application;
use App\Models\NodeWorkload;
use App\Models\ScheduledTask;
use App\Models\Service;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves fields of a scheduled task and records `ui.scheduled_task.updated` with the names of the changed fields
 * only (the command can contain secrets). Used by Livewire Project\Shared\ScheduledTask\Show and the Svelte section
 * (Sections\ScheduledTasksSection). The caller authorizes `update` on the resource and the task and validates the input.
 */
class UpdateScheduledTask
{
    use AsAction;

    /**
     * @param  array{enabled?: bool, name?: string, command?: string, frequency?: string, container?: ?string, timeout?: int, use_shell?: bool}  $attributes
     * @return array<int, string> Names of the task fields the save changed.
     */
    public function handle(Application|Service|NodeWorkload $resource, ScheduledTask $task, array $attributes): array
    {
        foreach ($attributes as $field => $value) {
            $task->{$field} = $value;
        }
        $changedFields = auditChangedFields($task);
        $task->save();

        if ($changedFields !== []) {
            auditLog('ui.scheduled_task.updated', [
                ...self::auditContext($resource, $task),
                'changed_fields' => $changedFields,
            ]);
        }

        return $changedFields;
    }

    /**
     * @return array{team_id: int|null, scheduled_task_uuid: string, scheduled_task_name: string, resource_type: string, resource_uuid: string, resource_name: string}
     */
    public static function auditContext(Application|Service|NodeWorkload $resource, ScheduledTask $task): array
    {
        return [
            'team_id' => $resource->team()?->id,
            'scheduled_task_uuid' => $task->uuid,
            'scheduled_task_name' => $task->name,
            'resource_type' => $resource->type(),
            'resource_uuid' => $resource->uuid,
            'resource_name' => $resource->name,
        ];
    }
}
