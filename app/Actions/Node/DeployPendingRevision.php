<?php

namespace App\Actions\Node;

use App\Enums\NodeOperationStatus;
use App\Models\Node;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use App\Models\User;
use DomainException;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Support\Str;
use InvalidArgumentException;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;
use Throwable;

/**
 * Deploys the revision that was requested while another operation of the workload was active on
 * the server (CreateDeploymentOperation). TransitionOperation queues it when that operation ends.
 *
 * Nobody waits for this deploy, so a refusal is stored as a failed deployment of the revision: it
 * shows in the deployment history and sends the deployment failed notification.
 */
class DeployPendingRevision
{
    use AsAction;

    /**
     * Also the next replica of a rollout (RollOutNodeWorkload): then `rollout_node_ids` has the
     * servers after this one, and the deploy keeps the notification group of the rollout.
     *
     * @param  array{revision_id: int, pull_policy: 'missing'|'newer', requested_by: int|null, rollout_node_ids?: list<int>, notification_group?: string|null, notification_group_size?: int}  $pending
     */
    public function handle(int $nodeId, array $pending): void
    {
        $node = Node::query()->find($nodeId);
        $revision = NodeWorkloadRevision::query()->find($pending['revision_id']);
        if ($node === null || $revision === null) {
            return;
        }
        $requestedBy = $pending['requested_by'] === null ? null : User::query()->find($pending['requested_by']);
        $rollout = array_values($pending['rollout_node_ids'] ?? []);
        $notificationGroup = $pending['notification_group'] ?? (string) Str::uuid();
        try {
            RollOutNodeWorkload::run($revision, [$node->id, ...$rollout], $requestedBy, $pending['pull_policy'], $notificationGroup, $pending['notification_group_size'] ?? null);
        } catch (Throwable $exception) {
            $this->recordFailure($node, $revision, $requestedBy, $pending['pull_policy'], $notificationGroup, $exception, $rollout);
        }
    }

    /** @param list<int> $rollout */
    private function recordFailure(Node $node, NodeWorkloadRevision $revision, ?User $requestedBy, string $pullPolicy, string $notificationGroup, Throwable $exception, array $rollout): void
    {
        // The guards of a deploy refuse with a message for the user. Anything else is a bug.
        $expected = $exception instanceof DomainException
            || $exception instanceof InvalidArgumentException
            || $exception instanceof ModelNotFoundException
            || $exception::class === RuntimeException::class;
        if (! $expected) {
            report($exception);
        }
        $reason = match (true) {
            $exception instanceof ModelNotFoundException => "The application no longer runs on server {$node->name}.",
            $expected => $exception->getMessage(),
            default => 'An unexpected error stopped it. Check the Coolify logs.',
        };

        $workload = NodeWorkload::query()->find($revision->node_workload_id);
        if ($workload === null || $workload->team_id !== $node->team_id) {
            // A deleted application has no deployment history and nobody to notify.
            return;
        }
        if (NodeOperation::query()->where('notification_group', $notificationGroup)->where('node_id', $node->id)->exists()) {
            // The error came after the operation existed. The stale operation recovery dispatches it again.
            return;
        }
        $stopped = $rollout === [] ? '' : ' The deploy stopped here. The replicas on '.Node::query()->whereKey($rollout)->orderBy('id')->pluck('name')->implode(', ').' keep the previous version.';
        $error = $workload->redactLogText("The queued deployment did not start: {$reason}{$stopped}");
        try {
            NodeOperation::query()->create([
                'node_id' => $node->id,
                'node_workload_id' => $workload->id,
                'node_workload_revision_id' => $revision->id,
                'requested_by_id' => $requestedBy?->id,
                'command_type' => 'workload.deploy.v1',
                'idempotency_key' => "deploy:{$node->uuid}:{$revision->uuid}:".Str::uuid(),
                'status' => NodeOperationStatus::FAILED,
                'request' => ['revision_uuid' => $revision->uuid, 'configuration_hash' => $revision->configuration_hash, 'pull_policy' => $pullPolicy],
                'error' => $error,
                'completed_at' => now(),
                'notification_group' => $notificationGroup,
                'notification_group_size' => 1,
            ]);
            NotifyNodeDeployment::finishGroup($notificationGroup);
        } catch (Throwable $recordException) {
            report($recordException);
        }
    }
}
