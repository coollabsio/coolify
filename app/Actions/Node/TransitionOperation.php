<?php

namespace App\Actions\Node;

use App\Enums\NodeOperationStatus;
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

            $operation->update($attributes);
            if ($pending !== null) {
                DB::afterCommit(fn () => DeployPendingRevision::dispatch($operation->node_id, $pending));
            }
            if ($status->isFinal() && $operation->notification_group !== null) {
                // After the commit, so the check of the other servers of the deploy sees this end status.
                DB::afterCommit(fn () => NotifyNodeDeployment::forOperation($operation->fresh()));
            }

            return $operation->refresh();
        });
    }
}
