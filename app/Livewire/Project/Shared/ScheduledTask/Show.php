<?php

namespace App\Livewire\Project\Shared\ScheduledTask;

use App\Actions\ScheduledTask\DeleteScheduledTask;
use App\Actions\ScheduledTask\ExecuteScheduledTask;
use App\Actions\ScheduledTask\UpdateScheduledTask;
use App\Models\Application;
use App\Models\NodeWorkload;
use App\Models\ScheduledTask;
use App\Models\Service;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public Application|Service|NodeWorkload $resource;

    #[Locked]
    public ScheduledTask $task;

    #[Locked]
    public array $parameters;

    #[Locked]
    public string $type;

    #[Validate(['boolean'])]
    public bool $isEnabled = false;

    #[Validate(['string', 'required'])]
    public string $name;

    #[Validate(['string', 'required'])]
    public string $command;

    #[Validate(['string', 'required'])]
    public string $frequency;

    #[Validate(['string', 'nullable'])]
    public ?string $container = null;

    #[Validate(['integer', 'required', 'min:60', 'max:36000'])]
    public $timeout = 300;

    #[Validate(['boolean'])]
    public bool $useShell = true;

    #[Locked]
    public string $serverTimezone = 'UTC';

    public function mount(Application|Service|NodeWorkload $resource, ScheduledTask $task): void
    {
        $this->resource = $resource;
        $this->type = $resource->type();
        $this->parameters = get_route_parameters();
        $this->task = $resource->scheduled_tasks()->whereKey($task->id)->firstOrFail();
        $this->serverTimezone = $resource instanceof NodeWorkload
            ? (instanceSettings()->instance_timezone ?: config('app.timezone'))
            : getServerTimezone($this->task->server());
        $this->syncData();
    }

    /**
     * @return array<int, string> Names of the task fields the save changed.
     */
    private function syncData(bool $toModel = false): array
    {
        if ($toModel) {
            $this->validate();
            $isValid = validate_cron_expression($this->frequency);
            if (! $isValid) {
                $this->frequency = $this->task->frequency;
                throw new \Exception('Invalid Cron / Human expression.');
            }
            $changedFields = UpdateScheduledTask::run($this->resource, $this->task, [
                'enabled' => $this->isEnabled,
                'name' => str($this->name)->trim()->value(),
                'command' => str($this->command)->trim()->value(),
                'frequency' => str($this->frequency)->trim()->value(),
                'container' => str($this->container)->trim()->value(),
                'timeout' => (int) $this->timeout,
                'use_shell' => $this->useShell,
            ]);

            return $changedFields;
        } else {
            $this->isEnabled = $this->task->enabled;
            $this->name = $this->task->name;
            $this->command = auth()->user()?->can('update', $this->resource) ? $this->task->command : 'Hidden (only admins can view)';
            $this->frequency = $this->task->frequency;
            $this->container = $this->task->container;
            $this->timeout = $this->task->timeout ?? 300;
            $this->useShell = $this->task->use_shell ?? true;
        }

        return [];
    }

    public function toggleEnabled()
    {
        try {
            $this->authorize('update', $this->resource);
            $this->authorize('update', $this->task);
            $this->isEnabled = ! $this->isEnabled;
            UpdateScheduledTask::run($this->resource, $this->task, ['enabled' => $this->isEnabled]);
            $this->dispatch('success', $this->isEnabled ? 'Scheduled task enabled.' : 'Scheduled task disabled.');
        } catch (\Exception $e) {
            return handleError($e);
        }
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->resource);
            $this->authorize('update', $this->task);
            $this->syncData(true);
            $this->dispatch('success', 'Scheduled task updated.');
            $this->refreshTasks();
        } catch (\Exception $e) {
            return handleError($e);
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->resource);
            $this->authorize('update', $this->task);
            $this->syncData(true);
            $this->dispatch('success', 'Scheduled task updated.');
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function refreshTasks()
    {
        try {
            $this->task->refresh();
        } catch (\Exception $e) {
            return handleError($e);
        }
    }

    public function delete()
    {
        try {
            $this->authorize('delete', $this->resource);
            $this->authorize('delete', $this->task);
            DeleteScheduledTask::run($this->resource, $this->task);
            $this->dispatch('success', 'Scheduled task deleted.');
            $this->dispatch('scheduledTaskDeleted')->to(All::class);

            // Without true, the confirmation modal refreshes this deleted task.
            return true;
        } catch (\Exception $e) {
            return handleError($e);
        }
    }

    public function executeNow()
    {
        try {
            $this->authorize('update', $this->resource);
            $this->authorize('update', $this->task);
            ExecuteScheduledTask::run($this->resource, $this->task);
            $this->dispatch('success', 'Scheduled task executed.');
        } catch (\Exception $e) {
            return handleError($e);
        }
    }
}
