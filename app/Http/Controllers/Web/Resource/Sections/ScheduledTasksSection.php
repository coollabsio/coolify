<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\ScheduledTask\CreateScheduledTask;
use App\Actions\ScheduledTask\DeleteScheduledTask;
use App\Actions\ScheduledTask\ExecuteScheduledTask;
use App\Actions\ScheduledTask\UpdateScheduledTask;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Application;
use App\Models\NodeWorkload;
use App\Models\ScheduledTask;
use App\Models\ScheduledTaskExecution;
use App\Models\Service;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * The Scheduled tasks section of applications, services, and cluster applications or databases (Livewire
 * Project\Shared\ScheduledTask\All with its Add, Show, and Executions children): components/resource/sections/ScheduledTasks.svelte.
 * The page of a cluster stack has one list for each service (ClusterStackScheduledTasksSection).
 *
 * The task dialog opens with ?task_uuid= like the #[Url] property of All. The executions of the open task load with
 * a POST (the Livewire wire:poll), so SwitchToResourceTeam never runs for a poll.
 */
class ScheduledTasksSection extends Controller implements ResourceSection, SectionRoutes
{
    /** Executions::$logsPerPage. */
    private const LOG_LINES_PER_PAGE = 100;

    public static function routeNames(): array
    {
        return ['project.application.scheduled-tasks.show', 'project.service.scheduled-tasks.show', 'project.cluster-application.scheduled-tasks'];
    }

    public static function component(): string
    {
        return 'ScheduledTasks';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var Application|Service|NodeWorkload $resource */
        return self::listProps($resource, $request->route()->parameters(), (string) $request->query('task_uuid', ''));
    }

    /**
     * The props of one task list.
     *
     * @param  array<string, string>  $parameters  The route parameters of the resource.
     * @param  string  $taskUuid  The task whose dialog is open, or ''.
     * @return array<string, mixed>
     */
    public static function listProps(Application|Service|NodeWorkload $resource, array $parameters, string $taskUuid): array
    {
        $canUpdate = Gate::allows('update', $resource);
        $type = $resource->type();
        $tasks = $resource->scheduled_tasks()->get();

        $openTask = null;
        if ($taskUuid !== '') {
            // All::openTask(): a task of another resource is a 404.
            Gate::authorize('view', $resource);
            $openTask = $resource->scheduled_tasks()->where('uuid', $taskUuid)->firstOrFail()->uuid;
        }

        return [
            'type' => $type,
            'canUpdate' => $canUpdate,
            'canDelete' => Gate::allows('delete', $resource),
            'isRunning' => $resource->isRunning(),
            'containerNames' => self::containerNames($resource)->values()->all(),
            'serverTimezone' => $resource instanceof NodeWorkload
                ? (instanceSettings()->instance_timezone ?: config('app.timezone'))
                : getServerTimezone($resource->destination?->server),
            'openTask' => $openTask,
            'logLinesPerPage' => self::LOG_LINES_PER_PAGE,
            'tasks' => $tasks->map(fn (ScheduledTask $task): array => [
                'uuid' => $task->uuid,
                'name' => $task->name,
                'enabled' => (bool) $task->enabled,
                'disabledReason' => $task->disabled_reason,
                // Show::syncData(): only users who may update the resource see the command.
                'command' => $canUpdate ? $task->command : 'Hidden (only admins can view)',
                'frequency' => $task->frequency,
                'container' => $task->container,
                'timeout' => $task->timeout ?? 300,
                'useShell' => $task->use_shell ?? true,
                'status' => data_get($task->latest_log, 'status'),
            ])->values()->all(),
            'urls' => [
                'add' => route("project.{$type}.scheduled-tasks.add", $parameters, absolute: false),
                'task' => route("project.{$type}.scheduled-tasks.update", [...$parameters, 'task_uuid' => '__TASK__'], absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if (! in_array($type, ['application', 'service', 'cluster-application'], true)) {
            return;
        }
        Route::post('/scheduled-tasks', [self::class, 'add'])->name("project.{$type}.scheduled-tasks.add");
        Route::post('/scheduled-tasks/{task_uuid}', [self::class, 'update'])->name("project.{$type}.scheduled-tasks.update");
        Route::post('/scheduled-tasks/{task_uuid}/toggle', [self::class, 'toggle'])->name("project.{$type}.scheduled-tasks.toggle");
        Route::post('/scheduled-tasks/{task_uuid}/execute', [self::class, 'execute'])->name("project.{$type}.scheduled-tasks.execute");
        Route::post('/scheduled-tasks/{task_uuid}/delete', [self::class, 'delete'])->name("project.{$type}.scheduled-tasks.delete");
        Route::post('/scheduled-tasks/{task_uuid}/executions', [self::class, 'executions'])->name("project.{$type}.scheduled-tasks.executions");
        Route::get('/scheduled-tasks/{task_uuid}/executions/{execution_id}/download', [self::class, 'download'])
            ->whereNumber('execution_id')->name("project.{$type}.scheduled-tasks.download");
    }

    /**
     * Add::submit().
     */
    public function add(Request $request): JsonResponse
    {
        $resource = $this->resource($request);
        $this->authorize('update', $resource);
        if ($resource instanceof NodeWorkload && ! nodesEnabled()) {
            return SectionResponse::error('Nodes are turned off. Turn them on in Settings > Advanced to add a scheduled task.');
        }
        $request->validate([
            'name' => 'required|string',
            'command' => 'required|string',
            'frequency' => 'required|string',
            'container' => 'nullable|string',
            'timeout' => 'required|integer|min:60|max:36000',
            'useShell' => 'boolean',
        ], [], [
            'useShell' => 'run in a shell',
        ]);
        if (! validate_cron_expression((string) $request->input('frequency'))) {
            return SectionResponse::error('Invalid Cron / Human expression.');
        }

        CreateScheduledTask::run($resource, $resource->type(), [
            'name' => (string) $request->input('name'),
            'command' => (string) $request->input('command'),
            'frequency' => (string) $request->input('frequency'),
            'container' => $request->input('container') ?? '',
            'timeout' => $request->integer('timeout'),
            'use_shell' => $request->boolean('useShell', true),
        ]);

        return SectionResponse::toasts([['success', 'Success', 'Scheduled task added.']], ['saved' => true]);
    }

    /**
     * Show::submit().
     */
    public function update(Request $request): JsonResponse
    {
        [$resource, $task] = $this->task($request);
        $this->authorize('update', $resource);
        $this->authorize('update', $task);
        $request->validate([
            'isEnabled' => ['boolean'],
            'name' => ['string', 'required'],
            'command' => ['string', 'required'],
            'frequency' => ['string', 'required'],
            'container' => ['string', 'nullable'],
            'timeout' => ['integer', 'required', 'min:60', 'max:36000'],
            'useShell' => ['boolean'],
        ]);
        if (! validate_cron_expression((string) $request->input('frequency'))) {
            return SectionResponse::error('Invalid Cron / Human expression.');
        }

        UpdateScheduledTask::run($resource, $task, [
            'enabled' => $request->boolean('isEnabled'),
            'name' => str($request->input('name'))->trim()->value(),
            'command' => str($request->input('command'))->trim()->value(),
            'frequency' => str($request->input('frequency'))->trim()->value(),
            'container' => str($request->input('container'))->trim()->value(),
            'timeout' => $request->integer('timeout'),
            'use_shell' => $request->boolean('useShell'),
        ]);

        return SectionResponse::toasts([['success', 'Success', 'Scheduled task updated.']], ['saved' => true]);
    }

    /**
     * Show::toggleEnabled().
     */
    public function toggle(Request $request): JsonResponse
    {
        [$resource, $task] = $this->task($request);
        $this->authorize('update', $resource);
        $this->authorize('update', $task);

        $enabled = ! $task->enabled;
        UpdateScheduledTask::run($resource, $task, ['enabled' => $enabled]);

        return SectionResponse::success($enabled ? 'Scheduled task enabled.' : 'Scheduled task disabled.');
    }

    /**
     * Show::executeNow().
     */
    public function execute(Request $request): JsonResponse
    {
        [$resource, $task] = $this->task($request);
        $this->authorize('update', $resource);
        $this->authorize('update', $task);

        ExecuteScheduledTask::run($resource, $task);

        return SectionResponse::success('Scheduled task executed.');
    }

    /**
     * Show::delete() (confirmation dialog without a password, lib/confirmation.ts).
     */
    public function delete(Request $request): JsonResponse
    {
        [$resource, $task] = $this->task($request);
        $this->authorize('delete', $resource);
        $this->authorize('delete', $task);

        DeleteScheduledTask::run($resource, $task);

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Scheduled task deleted.']]);
    }

    /**
     * Executions (wire:poll.5000ms refreshExecutions, selectTask, polling): the last 20 executions, and the output of
     * the selected one. Only users who may update the resource read the output (Executions::canReadOutput()).
     */
    public function executions(Request $request): JsonResponse
    {
        [$resource, $task] = $this->task($request);
        $this->authorize('view', $resource);
        $request->validate(['selected' => ['nullable', 'integer']]);

        $server = $resource instanceof NodeWorkload ? null : $resource->destination?->server;
        $canReadOutput = Gate::allows('update', $resource);
        $executions = $task->executions()->take(20)->get();
        $selected = $request->filled('selected') ? $task->executions()->find($request->integer('selected')) : null;

        return response()->json([
            'canReadOutput' => $canReadOutput,
            'executions' => $executions->map(fn (ScheduledTaskExecution $execution): array => [
                'id' => $execution->id,
                'status' => $execution->status,
                'createdAt' => formatDateInServerTimezone(data_get($execution, 'created_at', now()), $server),
                'duration' => calculateDuration(data_get($execution, 'created_at'), data_get($execution, 'finished_at')),
                'finishedAgo' => Carbon::parse(data_get($execution, 'finished_at'))->diffForHumans(),
                'hasOutput' => strlen((string) $execution->message) > 0,
            ])->values()->all(),
            'selected' => $selected ? [
                'id' => $selected->id,
                'status' => $selected->status,
                'lines' => match (true) {
                    ! $canReadOutput => ['Hidden (only admins can view)'],
                    ! $selected->message => ['Waiting for task output...'],
                    default => explode("\n", $selected->message),
                },
                'hasOutput' => $canReadOutput && strlen((string) $selected->message) > 0,
            ] : null,
        ]);
    }

    /**
     * Executions::downloadLogs(): one of the last 20 executions, for users who may read the output.
     */
    public function download(Request $request): StreamedResponse
    {
        [$resource, $task] = $this->task($request);
        $this->authorize('update', $resource);
        $execution = $task->executions()->take(20)->get()->firstWhere('id', (int) $request->route('execution_id'));
        abort_if(! $execution, 404);

        return response()->streamDownload(function () use ($execution) {
            echo $execution->message;
        }, 'task-execution-'.$execution->id.'.log');
    }

    private function resource(Request $request): Application|Service|NodeWorkload
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        abort_unless($resource instanceof Application || $resource instanceof Service || $resource instanceof NodeWorkload, 404);

        return $resource;
    }

    /**
     * The task of the route, on the resource of the route (Show::mount() scopes it to the resource).
     *
     * @return array{0: Application|Service|NodeWorkload, 1: ScheduledTask}
     */
    private function task(Request $request): array
    {
        $resource = $this->resource($request);
        $task = $resource->scheduled_tasks()->where('uuid', (string) $request->route('task_uuid'))->firstOrFail();

        return [$resource, $task];
    }

    /**
     * All::mount(): the containers a task can run in.
     *
     * @return Collection<int, string>
     */
    private static function containerNames(Application|Service|NodeWorkload $resource): Collection
    {
        if ($resource instanceof Service) {
            return $resource->applications()->pluck('name')->merge($resource->databases()->pluck('name'));
        }
        // A cluster application has one container per server.
        if ($resource instanceof Application && $resource->build_pack === 'dockercompose') {
            return collect($resource->composeServicesWithoutParse())->keys();
        }

        return collect();
    }
}
