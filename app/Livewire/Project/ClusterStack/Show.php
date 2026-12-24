<?php

namespace App\Livewire\Project\ClusterStack;

use App\Enums\NodeWorkloadAction;
use App\Jobs\DeleteNodeStackJob;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Models\ScheduledTask;
use App\Support\ClusterLifecycle;
use App\Support\ClusterStackData;
use App\Support\ClusterStackSettings;
use Illuminate\Database\Eloquent\Collection;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Illuminate\View\View;
use Livewire\Attributes\Locked;
use Livewire\Component;
use RuntimeException;
use Throwable;

/**
 * A stack of Compose services on a cluster (decision 0023), with the pages of a v4 service: General
 * with the Compose file and its resources, Domains, Environment Variables, Persistent Storage,
 * Backups, Runtime Logs, Terminal, Scheduled Tasks, Webhooks, Deployments, and Danger Zone. The
 * pages that belong to one service show a block for each service, like the v4 Persistent Storage page.
 */
class Show extends Component
{
    use AuthorizesRequests;

    /** The route name suffix of each page. */
    public const SECTIONS = ['domains', 'environment-variables', 'storages', 'backups', 'logs', 'terminal', 'scheduled-tasks', 'webhooks', 'deployments', 'tags', 'resource-operations', 'danger'];

    #[Locked]
    public Project $project;

    #[Locked]
    public NodeStack $stack;

    #[Locked]
    public string $environmentUuid;

    #[Locked]
    public string $section = 'general';

    /** The `Delete stack` checkbox: also delete the volumes of the services and the shared volumes. */
    public bool $delete_volumes = true;

    public string $name = '';

    public string $composeRaw = '';

    /** The namespace of the services: `<service>.<dnsLabel>.coolify.internal`. */
    public string $dnsLabel = '';

    /** The Stack DNS label modal of the Domains page. */
    public bool $showDnsLabelModal = false;

    /** The v4 Git options of a Git stack (decision 0033). Its services build with them. */
    public bool $isGitSubmodulesEnabled = true;

    public bool $isGitLfsEnabled = true;

    public bool $isGitShallowCloneEnabled = true;

    public bool $isFailoverEnabled = true;

    public function mount(string $project_uuid, string $environment_uuid, string $stack_uuid): void
    {
        abort_unless(nodesInUse(), 404);
        $this->project = Project::query()->where('team_id', currentTeam()->id)->where('uuid', $project_uuid)->firstOrFail();
        $environment = $this->project->environments()->where('uuid', $environment_uuid)->firstOrFail();
        $this->stack = NodeStack::query()
            ->where('team_id', currentTeam()->id)
            ->where('project_id', $this->project->id)
            ->where('environment_id', $environment->id)
            ->where('uuid', $stack_uuid)
            ->firstOrFail();
        $this->authorize('view', $this->stack);
        $this->environmentUuid = $environment->uuid;
        $section = str((string) request()->route()?->getName())->after('project.cluster-stack.')->toString();
        $this->section = in_array($section, self::SECTIONS, true) ? $section : 'general';
        // Like the v4 scheduled task page: a link to a task that no service of this stack has is a 404.
        $taskUuid = request()->query('task_uuid');
        abort_if($this->section === 'scheduled-tasks' && is_string($taskUuid) && $taskUuid !== '' && ! ScheduledTask::query()
            ->where('uuid', $taskUuid)
            ->whereIn('node_workload_id', $this->stack->workloads()->select('id'))
            ->exists(), 404);
        $this->name = $this->stack->name;
        $this->dnsLabel = (string) $this->stack->dns_label;
        $this->loadGitOptions();
        // The Compose file can hold secrets, like a v4 service: only users who may change the stack see it.
        $this->composeRaw = auth()->user()->can('update', $this->stack) ? (string) $this->stack->compose_raw : '';
    }

    public function deploy(): void
    {
        $this->authorize('deploy', $this->stack);
        try {
            $this->showToasts(ClusterLifecycle::deployStack($this->stack, auth()->user())['toasts']);
        } catch (RuntimeException $exception) {
            $this->dispatch('error', $exception->getMessage());
        }
    }

    public function restart(): void
    {
        $this->lifecycle(NodeWorkloadAction::RESTART);
    }

    public function stop(): void
    {
        $this->lifecycle(NodeWorkloadAction::STOP);
    }

    /** Restarts one service of the stack, from the Compose resources table. */
    public function restartService(string $workloadUuid): void
    {
        try {
            $this->dispatch('success', ClusterStackSettings::restartService($this->stack, $workloadUuid, auth()->user()));
        } catch (RuntimeException $exception) {
            handleError($exception, $this);
        }
    }

    public function saveName(): void
    {
        $this->resetErrorBag('name');
        if (($message = ClusterStackSettings::saveName($this->stack, $this->name, auth()->user())) !== null) {
            $this->dispatch('success', $message);
        }
    }

    /** See ClusterStackSettings::saveDnsLabel(). */
    public function saveDnsLabel(): void
    {
        try {
            $this->resetErrorBag('dnsLabel');
            $message = ClusterStackSettings::saveDnsLabel($this->stack, $this->dnsLabel, auth()->user());
            $this->dnsLabel = (string) $this->stack->dns_label;
            $this->showDnsLabelModal = false;
            $this->dispatch('success', $message);
        } catch (ValidationException $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    /** Saves the Git options of a Git stack, like the v4 Advanced > Git settings. */
    public function saveGitOptions(): void
    {
        try {
            $this->dispatch('success', ClusterStackSettings::saveGitOptions($this->stack, [
                'is_git_submodules_enabled' => $this->isGitSubmodulesEnabled,
                'is_git_lfs_enabled' => $this->isGitLfsEnabled,
                'is_git_shallow_clone_enabled' => $this->isGitShallowCloneEnabled,
            ], auth()->user()));
        } catch (Throwable $exception) {
            handleError($exception, $this);
        } finally {
            $this->loadGitOptions();
        }
    }

    private function loadGitOptions(): void
    {
        $this->isGitSubmodulesEnabled = (bool) $this->stack->is_git_submodules_enabled;
        $this->isGitLfsEnabled = (bool) $this->stack->is_git_lfs_enabled;
        $this->isGitShallowCloneEnabled = (bool) $this->stack->is_git_shallow_clone_enabled;
        $this->isFailoverEnabled = $this->stack->is_failover_enabled !== false;
    }

    /** Saves the automatic failover setting of the stack (decision 0039). */
    public function saveFailover(): void
    {
        try {
            $this->dispatch('success', ClusterStackSettings::saveFailover($this->stack, $this->isFailoverEnabled, auth()->user()));
        } catch (Throwable $exception) {
            handleError($exception, $this);
        } finally {
            $this->loadGitOptions();
        }
    }

    /** Saves a new Compose file of a stack without Git (decision 0029); the next deploy applies it. */
    public function saveCompose(): void
    {
        $this->resetErrorBag('composeRaw');
        try {
            $message = ClusterStackSettings::saveCompose($this->stack, $this->composeRaw, auth()->user());
        } catch (RuntimeException $exception) {
            $this->dispatch('error', $exception->getMessage());

            return;
        }
        $this->composeRaw = (string) $this->stack->compose_raw;
        $this->dispatch('success', $message);
    }

    public function delete(string $password = ''): mixed
    {
        $this->authorize('delete', $this->stack);
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }
        DeleteNodeStackJob::dispatch($this->stack->id, auth()->id(), $this->delete_volumes);

        return redirectRoute($this, 'project.resource.index', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environmentUuid,
        ]);
    }

    /** Deletes a shared volume that no service of the stack mounts anymore (decision 0024). */
    public function deleteVolume(string $volumeUuid): void
    {
        $this->authorize('delete', $this->stack);
        try {
            $this->dispatch('success', ClusterStackSettings::deleteVolume($this->stack, $volumeUuid, auth()->user()));
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function render(): View
    {
        $this->stack->refresh();
        $workloads = ClusterStackData::workloads($this->stack);
        $routeParameters = [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environmentUuid,
            'stack_uuid' => $this->stack->uuid,
        ];
        $status = $this->stack->statusSummary();

        return view('livewire.project.cluster-stack.show', [
            'routeParameters' => $routeParameters,
            'status' => $status,
            'isRunning' => ! in_array($status, ['exited', 'not deployed'], true),
            'services' => $this->services($workloads),
            'workloads' => $workloads,
            'composeChanges' => ClusterStackData::composeChanges($this->stack),
            ...match ($this->section) {
                'general' => [],
                'storages' => ['volumes' => ClusterStackData::volumes($this->stack)],
                'deployments' => ['deployments' => ClusterStackData::deployments($this->stack)],
                default => [],
            },
        ]);
    }

    /**
     * One row for each service, with the columns of the current page.
     *
     * @param  Collection<int, NodeWorkload>  $workloads
     * @return list<array<string, mixed>>
     */
    private function services(Collection $workloads): array
    {
        return collect(ClusterStackData::services($this->stack, $workloads))
            ->map(fn (array $service, int $index): array => [
                ...$service,
                ...match ($this->section) {
                    'storages' => ['mounts' => ClusterStackData::mounts($workloads[$index])],
                    'backups' => ['backupSchedules' => ClusterStackData::backupSchedules($workloads[$index])],
                    default => [],
                },
            ])
            ->all();
    }

    private function lifecycle(NodeWorkloadAction $action): void
    {
        $this->showToasts(ClusterLifecycle::runStack($this->stack, $action, auth()->user())['toasts']);
    }

    /** @param  list<array{0: string, 1: ?string, 2: string}>  $toasts */
    private function showToasts(array $toasts): void
    {
        foreach ($toasts as [$type, $title, $description]) {
            $title === null ? $this->dispatch($type, $description) : $this->dispatch($type, $title, $description);
        }
    }
}
