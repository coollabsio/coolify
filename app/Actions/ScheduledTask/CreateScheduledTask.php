<?php

namespace App\Actions\ScheduledTask;

use App\Models\ScheduledTask;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Adds a scheduled task to an application, a service, a standalone PostgreSQL, or a cluster application and records
 * `ui.scheduled_task.created`. Used by Livewire Project\Shared\ScheduledTask\Add and the Svelte section
 * (Sections\ScheduledTasksSection). The caller authorizes `update` on the resource and validates the input.
 */
class CreateScheduledTask
{
    use AsAction;

    /**
     * @param  'application'|'service'|'standalone-postgresql'|'cluster-application'  $type
     * @param  array{name: string, command: string, frequency: string, container: ?string, timeout: int, use_shell: bool}  $data
     */
    public function handle(Model $resource, string $type, array $data): ScheduledTask
    {
        $task = new ScheduledTask;
        $task->name = $data['name'];
        $task->command = $data['command'];
        $task->frequency = $data['frequency'];
        $task->container = $data['container'];
        $task->timeout = $data['timeout'];
        $task->use_shell = $data['use_shell'];
        $task->team_id = $resource->team()->id;

        switch ($type) {
            case 'application':
                $task->application_id = $resource->id;
                break;
            case 'standalone-postgresql':
                $task->standalone_postgresql_id = $resource->id;
                break;
            case 'service':
                $task->service_id = $resource->id;
                break;
            case 'cluster-application':
                $task->node_workload_id = $resource->id;
                break;
        }
        $task->save();
        auditLog('ui.scheduled_task.created', [
            'team_id' => $task->team_id,
            'scheduled_task_uuid' => $task->uuid,
            'scheduled_task_name' => $task->name,
            'resource_type' => $type,
            'resource_uuid' => $resource->uuid,
            'resource_name' => $resource->name,
        ]);

        return $task;
    }
}
