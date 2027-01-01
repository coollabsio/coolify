<?php

namespace App\Jobs;

use App\Actions\Node\ClaimOperation;
use App\Actions\Node\DispatchWorkloadLifecycle;
use App\Actions\Node\FetchContainers;
use App\Actions\Node\SyncNodeWorkloadSet;
use App\Actions\Node\TransitionOperation;
use App\Actions\Node\VerifyWorkloadLifecycleConvergence;
use App\Enums\NodeOperationStatus;
use App\Enums\NodeWorkloadAction;
use App\Enums\NodeWorkloadDesiredState;
use App\Models\NodeOperation;
use App\Models\NodeWorkloadSetEntry;
use App\Support\NodeOperationHeartbeat;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\PendingDispatch;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\Client\RequestException;
use Illuminate\Queue\SerializesModels;
use Illuminate\Support\Sleep;
use Throwable;

class ManageNodeWorkloadJob implements ShouldQueue
{
    use Queueable, SerializesModels;

    public int $tries = 1;

    public int $timeout = 300;

    /** The dispatch attempts of the operation when this job was queued, so failed() leaves a newer replay alone. Null in a job of an older version. */
    public ?int $queuedAttemptCount = null;

    public function __construct(public int $operationId)
    {
        $operation = NodeOperation::query()->find($operationId);
        $this->queuedAttemptCount = (int) $operation?->attempt_count;
        // A Compose `stop_grace_period` (decision 0028) can be up to 600 seconds: the stop waits for it.
        $stopTimeout = data_get($operation?->request, 'stop_timeout_seconds');
        if (is_int($stopTimeout)) {
            $this->timeout = max($this->timeout, $stopTimeout + 150);
        }
    }

    /** Stale operation recovery leaves the operation alone while this job waits in the queue. */
    protected static function newPendingDispatch($job): PendingDispatch
    {
        NodeOperationHeartbeat::queued($job->operationId);

        return new PendingDispatch($job);
    }

    public function handle(): void
    {
        $operation = NodeOperation::query()->with(['node', 'workload', 'revision'])->findOrFail($this->operationId);
        // A higher count: another job (a replay queued while this one waited) dispatched the operation already.
        if ($operation->status->isFinal() || ($this->queuedAttemptCount !== null && $operation->attempt_count > $this->queuedAttemptCount)) {
            return;
        }
        NodeOperationHeartbeat::beat([$operation->id]);

        $entry = NodeWorkloadSetEntry::query()->where('node_id', $operation->node_id)->where('node_workload_id', $operation->node_workload_id)->where('instance', $operation->instance())->first();
        $action = NodeWorkloadAction::tryFrom((string) data_get($operation->request, 'action'));
        if ($entry !== null && in_array($action, [NodeWorkloadAction::STOP, NodeWorkloadAction::START, NodeWorkloadAction::REMOVE], true)
            && $operation->node->supportsCapability(SyncNodeWorkloadSet::CAPABILITY) === true) {
            $this->converge($operation, $entry, $action);

            return;
        }

        try {
            if ($operation->status === NodeOperationStatus::UNCERTAIN) {
                try {
                    $verification = $this->verify($operation);
                    if ($verification['converged']) {
                        ClaimOperation::run(
                            $operation,
                            NodeOperationStatus::SUCCEEDED,
                            result: [...($operation->result ?? []), 'verification' => $verification],
                        );

                        return;
                    }
                } catch (ConnectionException|RequestException) {
                    // Replaying the same command UUID is safe when inventory cannot confirm the result.
                }
            }

            if (ClaimOperation::run($operation, NodeOperationStatus::DISPATCHED) === null) {
                return;
            }
            $operation = TransitionOperation::run($operation, NodeOperationStatus::RUNNING);
            try {
                $result = DispatchWorkloadLifecycle::run($operation);
            } catch (RequestException $exception) {
                if (! DeployNodeWorkloadJob::wasInterrupted($exception)) {
                    throw $exception;
                }
                // A replay of a command that Sentinel started and never finished: the inventory decides.
                $result = ['command_interrupted' => true];
            }
            NodeOperationHeartbeat::beat([$operation->id]);
            $operation = TransitionOperation::run($operation, NodeOperationStatus::VERIFYING, result: $result);
            $verification = $this->verifyUntilConverged($operation);
            $result['verification'] = $verification;
            if (! $verification['converged']) {
                TransitionOperation::run($operation, NodeOperationStatus::FAILED, result: $result, error: 'The requested workload state was not reached.');

                return;
            }

            TransitionOperation::run($operation, NodeOperationStatus::SUCCEEDED, result: $result);
        } catch (ConnectionException) {
            if ($operation->refresh()->status->isFinal()) {
                // A Sentinel status event or recovery ended the operation first.
                return;
            }
            if ($operation->refresh()->status !== NodeOperationStatus::UNCERTAIN) {
                TransitionOperation::run($operation, NodeOperationStatus::UNCERTAIN, error: 'The workload lifecycle result is unknown.');
            }
        } catch (RequestException $exception) {
            if ($operation->refresh()->status->isFinal()) {
                // A Sentinel status event or recovery ended the operation first.
                return;
            }
            // 504: the command timed out or the connection closed, so it may have run. 409 "already running": it is still running. A 409 "not supported" stays a failure.
            if ($exception->response->status() === 504
                || ($exception->response->status() === 409 && str_contains($exception->response->body(), 'already running'))) {
                if ($operation->refresh()->status !== NodeOperationStatus::UNCERTAIN) {
                    TransitionOperation::run($operation, NodeOperationStatus::UNCERTAIN, error: 'The workload lifecycle result is unknown.');
                }

                return;
            }
            $reason = trim(mb_substr($exception->response->body(), 0, 2000));
            TransitionOperation::run($operation, NodeOperationStatus::FAILED, error: 'Flux rejected the workload lifecycle command with HTTP '.$exception->response->status().($reason === '' ? '.' : ": {$reason}"));
        } catch (Throwable $exception) {
            if ($operation->refresh()->status->isFinal()) {
                // A Sentinel status event or recovery ended the operation first.
                return;
            }
            TransitionOperation::run($operation, NodeOperationStatus::FAILED, error: mb_substr($exception->getMessage(), 0, 2000));
        }
    }

    /**
     * Sentinel converges the workload (decision 0026): a stop or a start changes the desired state of
     * its entry, and a removal removes the entry. The status events of Sentinel end the operation;
     * the job waits for them, so a move that runs it inline gets the result.
     */
    private function converge(NodeOperation $operation, NodeWorkloadSetEntry $entry, NodeWorkloadAction $action): void
    {
        try {
            if (ClaimOperation::run($operation, NodeOperationStatus::DISPATCHED) === null) {
                return;
            }
            SyncNodeWorkloadSet::rememberEntry($operation);
            if ($action === NodeWorkloadAction::REMOVE) {
                $entry->delete();
            } else {
                $entry->update([
                    'desired_state' => $action === NodeWorkloadAction::STOP ? NodeWorkloadDesiredState::STOPPED : NodeWorkloadDesiredState::RUNNING,
                    'node_operation_id' => $operation->id,
                    'redeploy' => false,
                ]);
            }
            $sync = SyncNodeWorkloadSet::run($operation->node, [$operation->workload->setId($operation->instance())]);
            $operation->refresh();
            $result = [...($operation->result ?? []), 'command_id' => $operation->uuid, 'converged_by' => 'sentinel', 'workload_set_generation' => $sync['generation']];
            if (! $sync['sent']) {
                if (! $operation->status->isFinal()) {
                    TransitionOperation::run($operation, NodeOperationStatus::UNCERTAIN, result: $result, error: 'Sentinel is not connected. It applies the change when it connects again.');
                }

                return;
            }
            if ($operation->status === NodeOperationStatus::DISPATCHED) {
                $operation = TransitionOperation::run($operation, NodeOperationStatus::RUNNING, result: $result);
            }
            $deadline = now()->addSeconds($this->timeout - 30);
            while (! $operation->refresh()->status->isFinal() && now()->lt($deadline)) {
                NodeOperationHeartbeat::beat([$operation->id]);
                Sleep::for(1)->seconds();
            }
        } catch (RequestException $exception) {
            $reason = trim(mb_substr($exception->response->body(), 0, 2000));
            if (! $operation->refresh()->status->isFinal()) {
                $operation = TransitionOperation::run($operation, NodeOperationStatus::FAILED, error: 'Flux rejected the desired set with HTTP '.$exception->response->status().($reason === '' ? '.' : ": {$reason}"));
                SyncNodeWorkloadSet::restoreEntry($operation);
            }
        } catch (Throwable $exception) {
            if (! $operation->refresh()->status->isFinal()) {
                $operation = TransitionOperation::run($operation, NodeOperationStatus::FAILED, error: mb_substr($exception->getMessage(), 0, 2000));
                SyncNodeWorkloadSet::restoreEntry($operation);
            }
        }
    }

    /** @return array{converged: bool, observed_at: mixed, runtime_id: ?string, state: string, image: ?string} */
    private function verify(NodeOperation $operation): array
    {
        try {
            FetchContainers::run($operation->node);
        } catch (ConnectionException|RequestException) {
            // Sentinel runs one command at a time, so the inventory read can time out behind a
            // long command. The stored inventory is older; the next attempt reads again.
        }

        return VerifyWorkloadLifecycleConvergence::run($operation);
    }

    /** @return array{converged: bool, observed_at: mixed, runtime_id: ?string, state: string, image: ?string} */
    private function verifyUntilConverged(NodeOperation $operation): array
    {
        for ($attempt = 1; $attempt <= 15; $attempt++) {
            $verification = $this->verify($operation);
            if ($verification['converged'] || $attempt === 15) {
                return $verification;
            }

            Sleep::for(1)->seconds();
        }

        throw new \LogicException('Lifecycle verification did not return a result.');
    }

    public function failed(?Throwable $exception): void
    {
        $operation = NodeOperation::query()->find($this->operationId);
        // This run dispatches at most once. A higher count is a newer replay, which keeps its own state.
        if ($operation !== null && ! $operation->status->isFinal() && ($this->queuedAttemptCount === null || $operation->attempt_count <= $this->queuedAttemptCount + 1)) {
            if ($operation->status === NodeOperationStatus::QUEUED) {
                ClaimOperation::run($operation, NodeOperationStatus::FAILED, error: 'The lifecycle worker stopped before dispatch.');
            } elseif ($operation->status !== NodeOperationStatus::UNCERTAIN) {
                ClaimOperation::run($operation, NodeOperationStatus::UNCERTAIN, error: 'The lifecycle worker stopped before it received a result.');
            }
        }
    }
}
