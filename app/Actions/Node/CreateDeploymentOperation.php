<?php

namespace App\Actions\Node;

use App\Enums\NodeOperationStatus;
use App\Enums\NodeWorkloadDesiredState;
use App\Models\Node;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use App\Models\User;
use App\Services\NodeStack\NodeStackCompose;
use App\Support\CpuArchitecture;
use App\Support\NodeImages;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use InvalidArgumentException;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

class CreateDeploymentOperation
{
    use AsAction;

    /**
     * @param  'missing'|'newer'  $pullPolicy  Use `newer` for user redeploys so mutable tags get the latest image.
     * @param  string|null  $notificationGroup  The same value for the deployment on each server of one deploy, which then sends one deploy notification (NotifyNodeDeployment). Null sends none.
     * @param  int  $notificationGroupSize  The number of servers of the deploy. The caller calls NotifyNodeDeployment::finishGroup() after the last server.
     * @param  list<array{0: int, 1: int}>  $rolloutPlacements  The placements `[node_id, instance]` of the other replicas that deploy after this one, in order (decision 0042, RollOutNodeWorkload).
     * @param  int  $instance  The replica of the workload on the Node (decision 0042).
     * @return array{operation: NodeOperation, created: bool, queued: bool} `queued` when another revision was requested while an
     *                                                                      operation is active: the returned one, after which DeployPendingRevision deploys it.
     */
    public function handle(Node $node, NodeWorkloadRevision $revision, ?User $requestedBy = null, string $pullPolicy = 'missing', bool $partOfMove = false, ?string $notificationGroup = null, int $notificationGroupSize = 1, array $rolloutPlacements = [], int $instance = 1): array
    {
        $node->ensureCapability('workload.deploy.v1');
        if (! in_array($pullPolicy, ['missing', 'newer'], true)) {
            throw new InvalidArgumentException('The image pull policy is invalid.');
        }
        // No emulation (decision 0020): an image runs only on a Node of one of its CPU architectures.
        $mismatch = CpuArchitecture::mismatch($node, ReadImageArchitectures::forRevision($revision));
        if ($mismatch !== null) {
            throw new RuntimeException("{$mismatch} Coolify does not emulate another CPU architecture.");
        }
        // A local build exists only in the Podman store of this Node; there is nothing to pull.
        if (NodeImages::isLocalImage($revision->image)) {
            $pullPolicy = 'missing';
        }

        $deployment = DB::transaction(function () use ($node, $revision, $requestedBy, $pullPolicy, $partOfMove, $notificationGroup, $notificationGroupSize, $rolloutPlacements, $instance): array {
            $workload = NodeWorkload::query()
                ->whereKey($revision->node_workload_id)
                ->where('team_id', $node->team_id)
                ->whereHas('nodes', fn ($nodes) => $nodes->whereKey($node->id)->where('node_workload_nodes.instance', $instance))
                ->lockForUpdate()
                ->firstOrFail();
            $revision = NodeWorkloadRevision::query()
                ->whereKey($revision->id)
                ->where('node_workload_id', $workload->id)
                ->firstOrFail();
            if ($revision->mountsContainerSocket()) {
                // Every deploy of a user: a new or the same revision, a rollback, a build, and a move.
                NodeStackCompose::ensureMayMountContainerSocket($requestedBy, (int) $workload->team_id);
            }
            if (! $partOfMove) {
                $workload->ensureNotMovingVolumes();
            }
            // A stack volume pins every service that mounts it to its Node (decision 0024).
            $elsewhere = $workload->stackVolumes()->with('node')->whereNotNull('node_volumes.node_id')->where('node_volumes.node_id', '!=', $node->id)->first();
            if ($elsewhere !== null) {
                throw new RuntimeException(DispatchWorkloadDeployment::volumeElsewhereMessage($elsewhere, $workload));
            }
            // Each replica on the Node has its own operations (decision 0042).
            $active = NodeOperation::query()
                ->where('node_id', $node->id)
                ->where('node_workload_id', $workload->id)
                ->whereIn('command_type', ['workload.deploy.v1', 'workload.lifecycle.v1'])
                ->whereIn('status', [
                    NodeOperationStatus::QUEUED,
                    NodeOperationStatus::DISPATCHED,
                    NodeOperationStatus::RUNNING,
                    NodeOperationStatus::VERIFYING,
                    NodeOperationStatus::UNCERTAIN,
                ])
                ->latest('id')
                ->lockForUpdate()
                ->get()
                ->first(fn (NodeOperation $operation): bool => $operation->instance() === $instance);
            if ($active !== null && ($partOfMove || $active->node_workload_revision_id === $revision->id)) {
                return ['operation' => $active, 'created' => false, 'queued' => false];
            }

            if (filled(data_get($revision->configuration, 'resources')) && $node->supportsCapability('workload.resources.v1') !== true) {
                throw new RuntimeException('This server does not support workload resource settings. Upgrade Sentinel and try again.');
            }

            if (filled(data_get($revision->configuration, 'volumes'))) {
                $node->ensureReportedCapability('volume.mounts.v1');
            }

            if (filled($revision->secrets)) {
                $node->ensureReportedCapability('workload.secrets.v1');
                if ($revision->setsSecretFileOwner()) {
                    $node->ensureReportedCapability(DispatchWorkloadDeployment::SECRET_OWNER_CAPABILITY);
                }
            }

            if (filled(data_get($revision->configuration, 'health_check'))) {
                $node->ensureReportedCapability('workload.healthcheck.v1');
                if (str_starts_with(trim((string) data_get($revision->configuration, 'health_check.command')), '[')) {
                    $node->ensureReportedCapability(DispatchWorkloadDeployment::HEALTHCHECK_EXEC_CAPABILITY);
                }
            }

            if (filled(data_get($revision->configuration, 'files')) || filled(data_get($revision->configuration, 'file_mounts')) || filled(data_get($revision->configuration, 'cluster_ca'))) {
                $node->ensureReportedCapability(DispatchWorkloadDeployment::FILES_CAPABILITY);
            }

            if ($revision->mountsContainerSocket()) {
                $node->ensureReportedCapability(DispatchWorkloadDeployment::CONTAINER_SOCKET_CAPABILITY);
            }

            if (filled(data_get($revision->configuration, 'user'))) {
                $node->ensureReportedCapability(DispatchWorkloadDeployment::USER_CAPABILITY);
            }

            if (filled(data_get($revision->configuration, 'runtime_options'))) {
                $node->ensureReportedCapability(DispatchWorkloadDeployment::RUNTIME_OPTIONS_CAPABILITY);
            }
            EnsureNodeRuntimeOptions::run($node, $revision, $requestedBy, (int) $workload->team_id);

            if ($workload->node_stack_id !== null) {
                $node->ensureReportedCapability(DispatchWorkloadDeployment::DNS_SEARCH_CAPABILITY);
            }

            if ($active !== null) {
                // Only the newest request waits. The first request of the same revision keeps its user and pull policy.
                if (data_get($active->pending_deployment, 'revision_id') !== $revision->id) {
                    $active->update(['pending_deployment' => [
                        'revision_id' => $revision->id,
                        'pull_policy' => $pullPolicy,
                        'requested_by' => $requestedBy?->id,
                        'instance' => $instance,
                        // The rollout goes on from this server when the queued deploy succeeds.
                        ...($rolloutPlacements === [] ? [] : [
                            'rollout_placements' => array_values($rolloutPlacements),
                            'notification_group' => $notificationGroup,
                            'notification_group_size' => max(1, $notificationGroupSize),
                        ]),
                    ]]);
                }

                return ['operation' => $active, 'created' => false, 'queued' => true];
            }

            EnsureNodeAcceptsDeployment::run($node->fresh(['cluster']), $revision);
            $workload->update(['desired_state' => NodeWorkloadDesiredState::RUNNING]);

            $operation = CreateOperation::run(
                $node,
                'workload.deploy.v1',
                "deploy:{$node->uuid}:{$revision->uuid}:".Str::uuid(),
                $workload,
                $revision,
                // A move shows its own row in the deployment history; its deploy is part of it.
                [
                    'revision_uuid' => $revision->uuid,
                    'configuration_hash' => $revision->configuration_hash,
                    'pull_policy' => $pullPolicy,
                    'instance' => $instance,
                    ...($partOfMove ? ['part_of_move' => true] : []),
                    ...($rolloutPlacements === [] ? [] : ['rollout_placements' => array_values($rolloutPlacements)]),
                ],
                $requestedBy,
            );
            if ($notificationGroup !== null) {
                $operation->update(['notification_group' => $notificationGroup, 'notification_group_size' => max(1, $notificationGroupSize)]);
            }

            return ['operation' => $operation, 'created' => true, 'queued' => false];
        });

        // What a mutable tag points to now, so a rollback to this deployment runs the same image (decision 0017).
        // A deploy that does not pull a newer image can run an older copy of the tag, so only `newer` records it.
        // The caller dispatches the operation after this, so the Node pulls after the read.
        $imageDigest = $deployment['created'] && $pullPolicy === 'newer' ? ReadImageArchitectures::currentDigest($revision) : null;
        if ($imageDigest !== null) {
            $deployment['operation']->update(['request' => [...$deployment['operation']->request, 'image_digest' => $imageDigest]]);
        }

        return $deployment;
    }
}
