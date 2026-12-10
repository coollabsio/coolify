<?php

namespace App\Actions\Node;

use App\Enums\NodeOperationStatus;
use App\Models\Node;
use App\Models\NodeOperation;
use Illuminate\Support\Facades\DB;
use InvalidArgumentException;
use Lorisleiva\Actions\Concerns\AsAction;

class TransitionOperation
{
    use AsAction;

    /**
     * @param  array<string, mixed>|null  $result
     * @param  bool  $countAttempt  False when a status event moves it to `DISPATCHED`: only a dispatch uses the replay budget.
     */
    public function handle(
        NodeOperation $operation,
        NodeOperationStatus $status,
        ?array $result = null,
        ?string $error = null,
        bool $countAttempt = true,
    ): NodeOperation {
        return DB::transaction(function () use ($operation, $status, $result, $error, $countAttempt): NodeOperation {
            $operation = NodeOperation::query()->lockForUpdate()->findOrFail($operation->id);
            if (! $operation->status->canTransitionTo($status)) {
                throw new InvalidArgumentException("Invalid server operation transition from {$operation->status->value} to {$status->value}.");
            }

            $attributes = ['status' => $status];
            if ($status === NodeOperationStatus::DISPATCHED) {
                if ($countAttempt) {
                    $attributes['attempt_count'] = $operation->attempt_count + 1;
                }
                $attributes['dispatched_at'] = now();
                $attributes['error'] = null;
            }
            if ($status === NodeOperationStatus::RUNNING && $operation->started_at === null) {
                $attributes['started_at'] = now();
            }
            if ($status->isFinal()) {
                $attributes['completed_at'] = now();
            }
            if ($result !== null) {
                $attributes['result'] = $result;
            }
            if ($status === NodeOperationStatus::SUCCEEDED) {
                $attributes['error'] = null;
            }
            if ($error !== null) {
                // Podman, Flux, and Sentinel errors can quote a runtime value of the workload.
                $attributes['error'] = $operation->workload?->redactLogText($error) ?? $error;
            }

            $pending = $status->isFinal() ? $operation->pending_deployment : null;
            if ($pending !== null) {
                $attributes['pending_deployment'] = null;
            }
            // The other replicas of a rollout (decision 0042). A newer queued deploy replaces the rest of this one.
            $rollout = $status->isFinal() ? array_values(array_map('intval', data_get($operation->request, 'rollout_node_ids') ?? [])) : [];
            $continuesRollout = $rollout !== [] && $pending === null && $status === NodeOperationStatus::SUCCEEDED;
            if ($rollout !== [] && $pending === null && ! $continuesRollout) {
                $names = Node::query()->whereKey($rollout)->orderBy('id')->pluck('name')->implode(', ');
                $attributes['error'] = trim(($attributes['error'] ?? $operation->error ?? '').' The deploy stopped here. The replicas on '.$names.' keep the previous version.');
            }

            $operation->update($attributes);
            if ($pending !== null) {
                DB::afterCommit(fn () => DeployPendingRevision::dispatch($operation->node_id, $pending));
            }
            if ($continuesRollout) {
                DB::afterCommit(fn () => DeployPendingRevision::dispatch($rollout[0], [
                    'revision_id' => $operation->node_workload_revision_id,
                    'pull_policy' => data_get($operation->request, 'pull_policy') === 'newer' ? 'newer' : 'missing',
                    'requested_by' => $operation->requested_by_id,
                    'rollout_node_ids' => array_slice($rollout, 1),
                    'notification_group' => $operation->notification_group,
                    'notification_group_size' => $operation->notification_group_size,
                ]));
            }
            if ($rollout !== [] && ! $continuesRollout && $operation->notification_group !== null) {
                // The servers after this one get no deployment: the group sends for the deployments that exist.
                DB::afterCommit(fn () => NotifyNodeDeployment::finishGroup($operation->notification_group));
            } elseif ($status->isFinal() && $operation->notification_group !== null) {
                // After the commit, so the check of the other servers of the deploy sees this end status.
                DB::afterCommit(fn () => NotifyNodeDeployment::forOperation($operation->fresh()));
            }

            return $operation->refresh();
        });
    }
}
