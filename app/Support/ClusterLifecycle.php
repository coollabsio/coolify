<?php

namespace App\Support;

use App\Actions\Node\DeployNodeStack;
use App\Actions\Node\DeployNodeWorkload;
use App\Actions\Node\MoveNodeWorkload;
use App\Actions\Node\QueueNodeWorkloadLifecycle;
use App\Enums\NodeOperationStatus;
use App\Enums\NodeWorkloadAction;
use App\Models\NodeOperation;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Facades\Gate;

/**
 * The heading actions of the cluster application and cluster stack pages, for both UIs: Livewire
 * Project\{ClusterApplication,ClusterStack}\Show and ResourceLayoutController (Svelte).
 *
 * Each action authorizes the user, and answers the toasts and the page to open. It throws when it fails: the caller
 * shows the error (handleError(), ToastsHandledErrors). A toast is [type, title or null, description]; the description
 * is HTML with escaped dynamic text, and a null title is the default title of the type.
 *
 * @phpstan-type LifecycleResult array{toasts: list<array{0: 'success'|'error'|'info', 1: ?string, 2: string}>, redirect: array{0: string, 1: array<string, string>}|null}
 */
final class ClusterLifecycle
{
    /**
     * Deploys the latest configuration on every server of the application and opens the deployment log, or the log of
     * its build. A stack service deploys with its whole stack, like a v4 service application.
     *
     * @return LifecycleResult
     */
    public static function deploy(NodeWorkload $workload, User $user): array
    {
        if ($workload->node_stack_id !== null) {
            $stack = $workload->stack;
            Gate::forUser($user)->authorize('deploy', $stack);
            DeployNodeStack::run($stack, $user);

            return self::result(redirect: ['project.cluster-stack.deployments', self::stackParameters($stack)]);
        }

        Gate::forUser($user)->authorize('deploy', $workload);
        if (! $workload->nodes()->exists()) {
            return self::notPlaced($workload);
        }
        ['operation' => $operation, 'build' => $build, 'queued' => $queued] = DeployNodeWorkload::run($workload, $user);
        if ($build !== null) {
            return self::result(redirect: ['project.cluster-application.build.show', [...self::workloadParameters($workload), 'build_uuid' => $build->uuid]]);
        }
        if ($operation === null) {
            return self::result([['info', null, $queued ? 'Deployment queued. It starts after the running operation.' : 'This '.$workload->kindLabel().' already has an active operation.']]);
        }

        return self::result(redirect: ['project.cluster-application.deployment.show', [...self::workloadParameters($workload), 'deployment_uuid' => $operation->uuid]]);
    }

    /**
     * Restarts or stops the application on every server, or removes its exited containers. The application stays placed
     * on its servers. A stack service restarts and stops with its whole stack, like a v4 service application.
     *
     * @return LifecycleResult
     */
    public static function run(NodeWorkload $workload, NodeWorkloadAction $action, User $user): array
    {
        $toasts = [];
        if ($workload->node_stack_id !== null && $action !== NodeWorkloadAction::REMOVE) {
            $stack = $workload->stack;
            Gate::forUser($user)->authorize('deploy', $stack);
            ['queued' => $queued, 'failures' => $failures] = QueueNodeWorkloadLifecycle::forStack($stack, $action, $user);
            if ($queued) {
                $toasts[] = ['success', null, str($action->value)->title().' of '.e($stack->name).' queued.'];
            }
            if ($failures !== []) {
                $toasts[] = ['error', $queued ? "Some services refused the {$action->value}." : "No service accepted the {$action->value}.", self::lines($failures)];
            }

            return self::result($toasts);
        }

        Gate::forUser($user)->authorize('deploy', $workload);
        if (! $workload->nodes()->exists()) {
            return self::notPlaced($workload);
        }
        $kind = $workload->kindLabel();
        ['operations' => $operations, 'failures' => $failures] = QueueNodeWorkloadLifecycle::run($workload, $action, $user);
        if ($operations !== []) {
            $toasts[] = match ($action) {
                NodeWorkloadAction::STOP => ['info', null, "Gracefully stopping {$kind}.<br/>It could take a while depending on the {$kind}."],
                NodeWorkloadAction::REMOVE => ['info', null, "Removing the {$kind} container."],
                default => ['success', null, str($action->value)->title().' command queued.'],
            };
        }
        if ($failures !== []) {
            $toasts[] = ['error', "Failed to {$action->value} the {$kind} on every server.", self::lines($failures)];
        }

        return self::result($toasts);
    }

    /**
     * Moves the application from one of its servers to another server of the same cluster and opens the log of the move.
     *
     * @return LifecycleResult
     */
    public static function move(NodeWorkload $workload, string $sourceUuid, string $targetUuid, User $user): array
    {
        Gate::forUser($user)->authorize('update', $workload);
        ['operation' => $operation] = MoveNodeWorkload::run($workload, $sourceUuid, $targetUuid, $user);

        return self::result(redirect: ['project.cluster-application.deployment.show', [...self::workloadParameters($workload), 'deployment_uuid' => $operation->uuid]]);
    }

    /**
     * Deploys every service of the stack, from the stack page.
     *
     * @return LifecycleResult
     */
    public static function deployStack(NodeStack $stack, User $user): array
    {
        Gate::forUser($user)->authorize('deploy', $stack);
        DeployNodeStack::run($stack, $user);

        return self::result([['success', null, 'Stack deployment queued. Each service deploys after the services it depends on.']]);
    }

    /**
     * Restarts or stops every service of the stack, from the stack page.
     *
     * @return LifecycleResult
     */
    public static function runStack(NodeStack $stack, NodeWorkloadAction $action, User $user): array
    {
        Gate::forUser($user)->authorize('deploy', $stack);
        ['queued' => $queued, 'failures' => $failures] = QueueNodeWorkloadLifecycle::forStack($stack, $action, $user);
        $reasons = e(implode(' ', $failures));
        if (! $queued) {
            return self::result([['error', null, "No service accepted the {$action->value}.".($failures === [] ? '' : " {$reasons}")]]);
        }

        return self::result([['success', null, str($action->value)->title().' of '.e($stack->name).' queued.'.($failures === [] ? '' : " Some services refused it: {$reasons}")]]);
    }

    /**
     * The deployments of the application. The deploy on the target of a move is part of the move row, not a row of its own.
     *
     * @return Builder<NodeOperation>
     */
    public static function deployments(NodeWorkload $workload): Builder
    {
        return NodeOperation::query()
            ->where('node_workload_id', $workload->id)
            ->whereIn('command_type', NodeOperation::DEPLOYMENT_COMMAND_TYPES)
            ->where(fn (Builder $query) => $query->whereNull('request->part_of_move')->orWhere('request->part_of_move', false))
            ->whereNotIn('uuid', NodeOperation::query()
                ->where('node_workload_id', $workload->id)
                ->where('command_type', 'workload.move.v1')
                ->whereNotNull('result->deployment_operation_uuid')
                ->select('result->deployment_operation_uuid'));
    }

    /**
     * The deployment log of an active deployment, for the "Deploying… View log" indicator.
     */
    public static function runningDeploymentUrl(NodeWorkload $workload, bool $absolute = true): ?string
    {
        $uuid = self::deployments($workload)
            ->whereIn('status', [
                NodeOperationStatus::QUEUED,
                NodeOperationStatus::DISPATCHED,
                NodeOperationStatus::RUNNING,
                NodeOperationStatus::VERIFYING,
            ])
            ->latest('id')
            ->value('uuid');

        return $uuid === null ? null : route('project.cluster-application.deployment.show', [...self::workloadParameters($workload), 'deployment_uuid' => $uuid], $absolute);
    }

    /**
     * @return array{project_uuid: string, environment_uuid: string, workload_uuid: string}
     */
    private static function workloadParameters(NodeWorkload $workload): array
    {
        return ['project_uuid' => $workload->project->uuid, 'environment_uuid' => $workload->environment->uuid, 'workload_uuid' => $workload->uuid];
    }

    /**
     * @return array{project_uuid: string, environment_uuid: string, stack_uuid: string}
     */
    private static function stackParameters(NodeStack $stack): array
    {
        return ['project_uuid' => $stack->project->uuid, 'environment_uuid' => $stack->environment->uuid, 'stack_uuid' => $stack->uuid];
    }

    /**
     * @return LifecycleResult
     */
    private static function notPlaced(NodeWorkload $workload): array
    {
        return self::result([['error', 'This '.$workload->kindLabel().' is not placed on any server.', 'Delete it from the Danger Zone and create it again on a cluster.']]);
    }

    /**
     * @param  list<string>  $failures
     */
    private static function lines(array $failures): string
    {
        return implode('<br>', array_map(e(...), $failures));
    }

    /**
     * @param  list<array{0: 'success'|'error'|'info', 1: ?string, 2: string}>  $toasts
     * @param  array{0: string, 1: array<string, string>}|null  $redirect
     * @return LifecycleResult
     */
    private static function result(array $toasts = [], ?array $redirect = null): array
    {
        return ['toasts' => $toasts, 'redirect' => $redirect];
    }
}
