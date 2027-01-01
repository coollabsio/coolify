<?php

namespace App\Support;

use App\Actions\Node\RunNodeDeploymentCommand;
use App\Enums\NodeBuildStatus;
use App\Enums\NodeOperationStatus;
use App\Models\Node;
use App\Models\NodeBuild;
use App\Models\NodeBuildLogLine;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use Illuminate\Support\Carbon;

/**
 * The log of one deployment or build of a cluster application, for both UIs: Livewire Project\ClusterApplication\Show and
 * Sections\ClusterDeploymentsSection (Svelte).
 */
final class ClusterDeploymentLog
{
    /**
     * The deploy that the log viewer shows: a deployment with the build that made its
     * image, or a build that has deployed nothing (yet). On the build page of a build
     * that deployed, the view follows its deployment.
     *
     * @param  'deployment'|'build'  $kind
     * @return array{uuid: string, status: string, statusType: string, isActive: bool, duration: ?string, build: ?array<string, mixed>, deployStarted: bool, deployOpen: bool, deployNote: ?string, lines: list<array{timestamp: string, line: string, stderr: bool}>}
     */
    public static function for(NodeWorkload $workload, string $kind, string $uuid): array
    {
        if ($kind === 'build') {
            $build = $workload->builds()->where('uuid', $uuid)->firstOrFail();
            $operation = $build->node_workload_revision_id === null ? null : NodeOperation::query()
                ->with(['node', 'revision'])
                ->where('node_workload_id', $workload->id)
                ->whereIn('command_type', NodeOperation::DEPLOYMENT_COMMAND_TYPES)
                ->where('node_workload_revision_id', $build->node_workload_revision_id)
                ->latest('id')
                ->first();
        } else {
            // The deploy on the target of a move has no row of its own: its link shows the move.
            $moveUuid = NodeOperation::query()
                ->where('node_workload_id', $workload->id)
                ->where('command_type', 'workload.move.v1')
                ->where('result->deployment_operation_uuid', $uuid)
                ->value('uuid');
            $operation = ClusterLifecycle::deployments($workload)
                ->with(['node', 'revision.build'])
                ->where('uuid', $moveUuid ?? $uuid)
                ->firstOrFail();
            $build = $operation->revision?->build;
        }

        return [
            'uuid' => $operation?->uuid ?? $build->uuid,
            'build' => $build ? [
                'uuid' => $build->uuid,
                'status' => $build->status->deploymentLabel(),
                'statusType' => $build->status->badgeType(),
                'isActive' => ! $build->status->isFinal(),
                // Only the current step is open: the build until its deploy starts.
                'open' => $operation === null,
                'duration' => $build->started_at && $build->finished_at ? calculateDuration($build->started_at, $build->finished_at) : null,
                'lines' => self::buildLines($build),
            ] : null,
            'status' => $operation ? $operation->deploymentStatusLabel() : $build->status->deploymentLabel(),
            // The Deploy step shows the status of the operation itself, also while it waits in the queue.
            'deployStatus' => $operation?->status->label(),
            'statusType' => $operation?->status->badgeType() ?? $build->status->badgeType(),
            'isActive' => $operation ? $operation->status->isActive() : ! $build->status->isFinal(),
            'duration' => match (true) {
                $operation === null => null,
                $operation->completed_at !== null => calculateDuration($operation->created_at, $operation->completed_at),
                $operation->status->isActive() => calculateDuration($operation->created_at, now()),
                default => null,
            },
            // Without an operation the deploy never started: its step shows no status, only the note.
            'deployStarted' => $operation !== null,
            'deployOpen' => $operation !== null || $build === null,
            'deployNote' => $operation ? null : match ($build->status) {
                NodeBuildStatus::QUEUED, NodeBuildStatus::RUNNING => 'The deploy starts when the build succeeds.',
                NodeBuildStatus::FAILED => 'The deploy did not start because the build failed.',
                NodeBuildStatus::CANCELLED => 'The deploy did not start because the build was cancelled.',
                NodeBuildStatus::SUCCEEDED => 'Nothing was deployed. The application has no server.',
            },
            'lines' => $operation ? self::deploymentLines($workload, $operation) : [],
        ];
    }

    /**
     * The build log like the v4 deployment log: error lines of the builder and BuildKit are red, and a failed
     * build ends with its reason.
     *
     * @return list<array{timestamp: string, line: string, stderr: bool}>
     */
    private static function buildLines(NodeBuild $build): array
    {
        $lines = $build->logLines()->orderBy('id')->get()
            ->map(fn (NodeBuildLogLine $line): array => [
                'timestamp' => $line->logged_at->format('Y-M-d H:i:s'),
                'line' => $line->line,
                'stderr' => preg_match('/^(error: |#\d+ ERROR: | ERRO )/', $line->line) === 1,
            ])->all();
        if ($build->status === NodeBuildStatus::FAILED && filled($build->error)) {
            $lines[] = [
                'timestamp' => ($build->finished_at ?? $build->updated_at)->format('Y-M-d H:i:s'),
                'line' => 'Build failed: '.$build->error,
                'stderr' => true,
            ];
        }

        return $lines;
    }

    /**
     * A status event of Sentinel as a log line for the user. The reason texts come from the
     * Sentinel binary; known ones get plain wording, others lose their "Sentinel" subject. Null
     * for an event that repeats what the line before it said.
     */
    private static function sentinelEventLine(string $status, string $reason, bool $hasHealthCheck): ?string
    {
        $healthy = $hasHealthCheck ? 'healthy' : 'running';
        $known = [
            'Sentinel deploys the revision.' => 'Deploying the new version.',
            'Sentinel started the new container and waits until it is healthy.' => $hasHealthCheck
                ? 'Started the new container. Waiting until it is healthy.'
                : 'Started the new container. Waiting until it keeps running, because no health check is set.',
            'Sentinel waits until the new container is healthy.' => null,
            'Sentinel started the container.' => 'Started the container.',
            'Sentinel started the container again, and it runs.' => 'Started the container again. It is running.',
            'Sentinel waits for Coolify before it deploys the revision.' => 'Waiting for Coolify before the deployment starts.',
            'Sentinel waits for Coolify to send the revision again.' => 'Waiting for Coolify to send the deployment again.',
            'The container stopped again. Sentinel starts it again after a backoff.' => 'The container stopped again. It starts again after a short wait.',
            'The container stopped. Sentinel started it again.' => 'The container stopped and was started again.',
        ];
        if (array_key_exists($reason, $known)) {
            $text = $known[$reason];
        } elseif (preg_match('/^Sentinel waits for network revision \d+\.$/', $reason)) {
            $text = 'Waiting for the cluster network to update.';
        } else {
            $text = preg_replace_callback('/^Sentinel (\w)/', fn (array $match): string => strtoupper($match[1]), $reason);
            $text = $text === '' ? null : $text;
        }
        $outcome = match ($status) {
            'healthy' => "The container is {$healthy}.",
            'failed' => 'The deployment failed.',
            'stopped' => 'The container is stopped.',
            'removed' => 'The containers are removed.',
            default => null,
        };
        if ($outcome === null) {
            return $text ?? ($reason === '' ? 'Deployment in progress.' : null);
        }

        return $text === null || $outcome === $text ? $outcome : "{$outcome} {$text}";
    }

    /**
     * Operations do not store raw command output, so the log is built from the
     * recorded lifecycle timestamps, the Sentinel verification, and the error.
     *
     * @param  bool  $nested  The lines of the target deploy inside a move log: without the lines that the move
     *                        shows itself (queue, revision, end status, error).
     * @return list<array{timestamp: string, line: string, stderr: bool}>
     */
    private static function deploymentLines(NodeWorkload $workload, NodeOperation $operation, bool $nested = false): array
    {
        $lines = [];
        $add = function ($at, string $line, bool $stderr = false) use (&$lines): void {
            $lines[] = ['timestamp' => Carbon::parse($at)->format('Y-M-d H:i:s'), 'line' => $line, 'stderr' => $stderr];
        };
        $nodeName = $operation->node?->name ?? 'the server';
        // The log names only an automatic trigger, not the user who queued the operation.
        $queuedBy = $operation->isAutomaticFailover() ? ' by automatic failover.' : '.';

        $isMove = $operation->command_type === 'workload.move.v1';
        $targetName = null;
        $inner = null;
        if ($isMove) {
            $targetName = Node::query()->where('team_id', $workload->team_id)
                ->where('uuid', data_get($operation->request, 'target_node_uuid'))->value('name');
            $add($operation->created_at, 'Move to '
                .($targetName ?? 'another server').' queued'.$queuedBy);
            // The deploy on the target that the move runs; its steps are part of this log.
            $innerUuid = data_get($operation->result, 'deployment_operation_uuid');
            $inner = is_string($innerUuid) ? NodeOperation::query()->with(['node', 'revision'])
                ->where('node_workload_id', $operation->node_workload_id)
                ->where('uuid', $innerUuid)
                ->first() : null;
        } elseif (! $nested) {
            $add($operation->created_at, 'Deployment queued'.$queuedBy);
        }
        if ($operation->revision && ! $nested) {
            $add($operation->created_at, "Revision {$operation->revision->uuid} uses image {$operation->revision->image}.");
            if ($build = $operation->revision->build) {
                $add($operation->created_at, $build->source_type->usesGit()
                    ? 'The image was built from '.($build->commit_sha ? "commit {$build->commit_sha} of " : '')."branch {$build->git_branch}."
                    : 'The image was built from the Dockerfile of the application.');
            }
        }
        $pullPolicy = data_get($operation->request, 'pull_policy');
        if ($pullPolicy && ! $nested) {
            $add($operation->created_at, $pullPolicy === 'newer' ? 'The image is pulled when a newer version exists.' : 'The image is pulled only when it is missing on the server.');
        }
        if (filled(data_get($operation->result, 'fetched_image')) && $inner === null) {
            // The copy from a peer runs before the command goes to Sentinel (decision 0030).
            $add($operation->dispatched_at ?? $operation->updated_at, self::fetchedImageLine((array) $operation->result));
        } elseif (filled($copyUuid = data_get($operation->result, 'image_copy_operation_uuid'))) {
            // A copy that runs now: its progress, written every few seconds.
            $copy = NodeOperation::query()->where('node_workload_id', $operation->node_workload_id)->where('uuid', $copyUuid)->first();
            if ($copy !== null && ! $copy->status->isFinal()) {
                $size = (int) data_get($copy->result, 'size_bytes', 0);
                $add($copy->updated_at, 'Copying the image from server '.data_get($copy->result, 'source', 'another server')
                    .($size > 0 ? ': '.formatBytes((int) data_get($copy->result, 'bytes_sent', 0)).' of '.formatBytes($size).' sent.' : '.'));
            }
        }
        foreach (RunNodeDeploymentCommand::logLines((array) $operation->result, 'pre') as [$line, $stderr]) {
            $add($operation->dispatched_at ?? $operation->updated_at, $line, $stderr);
        }
        if ($isMove) {
            if ($operation->started_at) {
                $add($operation->started_at, "Move started. The {$workload->kindLabel()} keeps running on {$nodeName} until it is ready on ".($targetName ?? 'the target server').'.');
            }
        } else {
            if ($operation->dispatched_at) {
                $attempt = $operation->attempt_count > 1 ? " (attempt {$operation->attempt_count})" : '';
                $add($operation->dispatched_at, "Sent the deployment to {$nodeName}{$attempt}.");
            }
            if ($operation->started_at) {
                $add($operation->started_at, 'Deployment started.');
            }
        }
        if ($operation->command_type === 'workload.move.v1' && data_get($operation->result, 'stateful')) {
            // Moves before per-pass progress stored only the last pass under `transfer`.
            $legacy = data_get($operation->result, 'transfer');
            $transfers = data_get($operation->result, 'transfers')
                ?? (is_array($legacy) ? [data_get($legacy, 'pass', 'warm') => $legacy] : []);
            foreach (['warm', 'final', 'verify'] as $pass) {
                $transfer = $transfers[$pass] ?? null;
                if (! is_array($transfer)) {
                    continue;
                }
                if ($pass === 'verify') {
                    $add($operation->updated_at, match ((string) data_get($transfer, 'state')) {
                        'succeeded' => 'Volume check: every file matches the source.',
                        'failed' => 'Volume check: the copy does not match the source.',
                        default => 'Volume check: comparing every file with the source.',
                    });

                    continue;
                }
                $done = (int) data_get($transfer, 'bytes_done', 0);
                $state = (string) data_get($transfer, 'state', 'running');
                $add($operation->updated_at, match (true) {
                    $state === 'succeeded' && $done === 0 => "Volume copy, {$pass} pass: no changes to copy.",
                    $state === 'succeeded' => "Volume copy, {$pass} pass: ".formatBytes($done).' copied.',
                    default => "Volume copy, {$pass} pass: ".formatBytes($done).' of '.formatBytes((int) data_get($transfer, 'bytes_total', 0))." ({$state}).",
                });
            }
            if (data_get($operation->result, 'source_stopped')) {
                $add($operation->updated_at, 'The source container was stopped for the final copy.');
            }
            if (data_get($operation->result, 'switched')) {
                $add($operation->updated_at, data_get($operation->result, 'switched_back')
                    ? 'The volumes were switched back to the source server.'
                    : 'The volumes were switched to the target server.');
            }
        }
        // The status events of Sentinel when it converges the workload (decision 0026).
        $hasHealthCheck = filled(data_get($operation->revision?->configuration, 'health_check'));
        $previous = null;
        foreach ((array) data_get($operation->result, 'sentinel_events', []) as $event) {
            $line = self::sentinelEventLine((string) data_get($event, 'status'), trim((string) data_get($event, 'reason')), $hasHealthCheck);
            if ($line === null || $line === $previous) {
                continue;
            }
            $previous = $line;
            $add(data_get($event, 'at') ?? $operation->updated_at, $line, data_get($event, 'status') === 'failed');
        }
        $verification = data_get($operation->result, 'verification');
        if (is_array($verification)) {
            $containerName = data_get($operation->result, 'name', 'The container');
            $state = data_get($verification, 'state', 'unknown');
            $add(
                data_get($verification, 'observed_at') ?? $operation->completed_at ?? $operation->updated_at,
                data_get($verification, 'converged')
                    ? "Container {$containerName} is {$state}."
                    : "Container {$containerName} did not reach the desired state. Current state: {$state}.",
                ! data_get($verification, 'converged'),
            );
        }

        if ($inner !== null) {
            $add($inner->created_at, 'The '.$workload->kindLabel().' starts on '.($inner->node?->name ?? $targetName ?? 'the target server').'.');
            foreach (self::deploymentLines($workload, $inner, nested: true) as $line) {
                $lines[] = $line;
            }
            $removalUuid = data_get($operation->result, 'removal_operation_uuid');
            $removal = is_string($removalUuid) ? NodeOperation::query()->where('node_workload_id', $operation->node_workload_id)->where('uuid', $removalUuid)->first() : null;
            if ($removal !== null) {
                $add($removal->completed_at ?? $removal->updated_at, match ($removal->status) {
                    NodeOperationStatus::SUCCEEDED => "The old container on {$nodeName} was removed.",
                    NodeOperationStatus::FAILED, NodeOperationStatus::TIMED_OUT, NodeOperationStatus::UNCERTAIN => "The old container on {$nodeName} could not be removed. ".$removal->error,
                    default => "Coolify removes the old container on {$nodeName}.",
                }, in_array($removal->status, [NodeOperationStatus::FAILED, NodeOperationStatus::TIMED_OUT, NodeOperationStatus::UNCERTAIN], true));
            }
        }
        if ($nested) {
            return $lines;
        }

        $finishedAt = $operation->completed_at ?? $operation->updated_at;
        $action = $isMove ? 'Move' : 'Deployment';
        match ($operation->status) {
            NodeOperationStatus::SUCCEEDED => $add($finishedAt, "{$action} finished successfully."),
            NodeOperationStatus::FAILED => $add($finishedAt, "{$action} failed.", true),
            NodeOperationStatus::TIMED_OUT => $add($finishedAt, 'The server did not report a result in time.', true),
            NodeOperationStatus::UNCERTAIN => $add($finishedAt, 'The result is uncertain. Recover the operation from the Activity page of the server.', true),
            NodeOperationStatus::CANCELLED => $add($finishedAt, "{$action} cancelled."),
            default => null,
        };
        foreach (preg_split('/\r\n|\r|\n/', trim((string) $operation->error)) as $errorLine) {
            if ($errorLine !== '') {
                $add($finishedAt, $errorLine, true);
            }
        }
        foreach (RunNodeDeploymentCommand::logLines((array) $operation->result, 'post') as [$line, $stderr]) {
            $add($finishedAt, $line, $stderr);
        }

        return $lines;
    }

    /**
     * The log line of a copy from a peer (decision 0030), for example "The image was copied from
     * server node-1 in 2.8 s: 12 MB of 61 MB sent. The server had the other layers already."
     *
     * @param  array<string, mixed>  $result
     */
    private static function fetchedImageLine(array $result): string
    {
        $line = 'The image was copied from server '.data_get($result, 'fetched_image');
        $seconds = data_get($result, 'fetched_image_seconds');
        if (is_numeric($seconds)) {
            $line .= ' in '.rtrim(rtrim(number_format((float) $seconds, 1, '.', ''), '0'), '.').' s';
        }
        $size = (int) data_get($result, 'fetched_image_size', 0);
        $sent = (int) data_get($result, 'fetched_image_sent', 0);
        if ($size > 0 && $sent === 0) {
            return $line.'. The server had every layer already, so nothing was sent.';
        }
        if ($size > 0) {
            return $line.': '.formatBytes($sent).' of '.formatBytes($size).' sent.'
                .($sent < $size * 0.95 ? ' The server had the other layers already.' : '');
        }

        return $line.'.';
    }
}
