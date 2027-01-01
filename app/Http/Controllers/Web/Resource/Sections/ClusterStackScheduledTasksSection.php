<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Models\NodeStack;
use App\Models\NodeWorkload;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;

/**
 * The Scheduled Tasks page of a cluster stack (cluster-stack/partials/scheduled-tasks.blade.php): one list for each service,
 * components/resource/sections/ClusterStackScheduledTasks.svelte. A service is a cluster application with its own Scheduled Tasks
 * page, so the lists use the endpoints of ScheduledTasksSection for that application.
 */
class ClusterStackScheduledTasksSection implements ResourceSection
{
    public static function routeNames(): array
    {
        return ['project.cluster-stack.scheduled-tasks'];
    }

    public static function component(): string
    {
        return 'ClusterStackScheduledTasks';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeStack $resource */
        $parameters = $request->route()->parameters();
        unset($parameters['stack_uuid']);
        $taskUuid = (string) $request->query('task_uuid', '');

        return [
            'services' => NodeWorkload::query()->where('node_stack_id', $resource->id)->orderBy('id')->get()
                ->map(fn (NodeWorkload $workload): array => [
                    'uuid' => $workload->uuid,
                    'title' => str($workload->stack_service)->headline()->toString(),
                    // ClusterResourceLayout::abortUnlessPageExists() has the 404 of a task that no service has.
                    'tasks' => ScheduledTasksSection::listProps($workload, [...$parameters, 'workload_uuid' => $workload->uuid], $workload->scheduled_tasks()->where('uuid', $taskUuid)->exists() ? $taskUuid : ''),
                ])->all(),
        ];
    }
}
