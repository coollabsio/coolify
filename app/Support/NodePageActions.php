<?php

namespace App\Support;

use App\Actions\Node\CleanupNodeImages;
use App\Actions\Node\ConfigureSentinelMetrics;
use App\Actions\Node\CreateLifecycleOperation;
use App\Actions\Node\CreateMoveOperation;
use App\Actions\Node\FetchContainers;
use App\Actions\Node\InstallSentinel;
use App\Actions\Node\PrepareNodeWorkloadRevision;
use App\Actions\Node\RenameNodeWorkloadDnsName;
use App\Actions\Node\RepairFluxTrust;
use App\Actions\Node\RollOutNodeWorkload;
use App\Actions\Node\RotateSentinelToken;
use App\Actions\Node\SetNodeBuildLimits;
use App\Actions\Node\UpgradeSentinel;
use App\Actions\Node\ValidateNode;
use App\Actions\Sentinel\FetchFluxNodeInformation;
use App\Actions\Sentinel\PingFluxConnection;
use App\Actions\Sentinel\RenewFluxCertificate;
use App\Enums\NodeWorkloadAction;
use App\Jobs\ManageNodeWorkloadJob;
use App\Jobs\MoveNodeWorkloadJob;
use App\Jobs\UpgradeNodeSentinelJob;
use App\Models\Node;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use App\Models\User;
use App\Rules\ValidServerIp;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use RuntimeException;
use Throwable;

/**
 * The actions of the cluster server pages, for Livewire\Node\Show and Livewire\Node\Metrics, and for the Svelte pages
 * (Web\Cluster\NodePages).
 *
 * Each method checks the policy and answers the toast that the page shows: [type, message]. A message is HTML with its
 * dynamic text escaped. An error is an exception; a ValidationException uses the field names of the Livewire forms.
 *
 * @phpstan-type Toast array{0: 'success'|'error'|'info'|'warning', 1: string}
 */
final class NodePageActions
{
    public function __construct(private Node $node, private User $user) {}

    /**
     * @param  array<string, mixed>  $connection
     * @return Toast
     */
    public function saveConnection(array $connection): array
    {
        $this->authorize('update');
        $validated = Validator::make(['connection' => $connection], [
            'connection.name' => 'required|string|max:255',
            'connection.description' => 'nullable|string|max:255',
            'connection.ip' => ['required', 'string', new ValidServerIp],
            'connection.user' => ['required', 'string', 'regex:/^[a-z_][a-z0-9_-]*[$]?$/i', 'max:255'],
            'connection.port' => 'required|integer|min:1|max:65535',
            'connection.settings.connection_timeout' => 'required|integer|min:1|max:300',
            'connection.settings.server_timezone' => 'required|timezone:all',
            'connection.settings.wildcard_domain' => 'nullable|url:http,https|max:255',
        ])->validate()['connection'];
        $validated['ip'] = trim($validated['ip'], '[]');
        $validated['settings'] = array_replace($this->node->fresh()->settings ?? [], $validated['settings']);
        $this->node->update($validated);

        return ['success', 'Connection settings saved.'];
    }

    /**
     * @param  array<string, mixed>  $imageCleanup
     * @return Toast
     */
    public function saveImageCleanup(array $imageCleanup): array
    {
        $this->authorize('update');
        $validated = Validator::make(['imageCleanup' => $imageCleanup], [
            'imageCleanup.frequency' => ['required', 'string', 'max:100'],
            'imageCleanup.threshold' => ['required', 'integer', 'min:1', 'max:100'],
        ])->validate()['imageCleanup'];
        if (! validate_cron_expression($validated['frequency'])) {
            throw new RuntimeException('The image cleanup frequency is not a valid cron expression.');
        }
        $this->node->update([
            'image_cleanup_frequency' => $validated['frequency'],
            'image_cleanup_threshold' => (int) $validated['threshold'],
        ]);

        return ['success', 'Image cleanup settings saved.'];
    }

    /**
     * Queues an image cleanup now. It waits while a build or a deploy runs on the server.
     *
     * @return Toast
     */
    public function cleanupImages(): array
    {
        $this->authorize('update');
        $operation = CleanupNodeImages::start($this->node, $this->user, 'manual');

        return ['success', $operation->wasRecentlyCreated ? 'Image cleanup queued.' : 'An image cleanup is already queued or running.'];
    }

    /**
     * Only a team admin changes the build slots and the BuildKit limits (NodePolicy::update).
     *
     * @param  array<string, mixed>  $limits
     * @return Toast
     */
    public function saveBuildLimits(array $limits): array
    {
        $this->authorize('update');
        SetNodeBuildLimits::run($this->node, $limits, $this->user);

        return ['success', 'Build settings saved.'];
    }

    /**
     * Allows GPU workloads on the server (decision 0032). A CDI device gives a container device
     * nodes and driver files of the host, so only a team admin turns it on.
     *
     * @return Toast
     */
    public function saveGpu(bool $enabled): array
    {
        $this->authorize('update');
        $this->node->update(['is_gpu_enabled' => $enabled]);

        return ['success', $enabled
            ? 'GPU workloads are allowed on this server.'
            : 'GPU workloads are not allowed on this server. Running GPU containers keep running until their next deploy.'];
    }

    /** @return Toast */
    public function validateNode(): array
    {
        $this->authorize('manageSentinel');
        ValidateNode::run($this->node);

        return ['success', 'Server validation completed.'];
    }

    /** @return Toast */
    public function refreshInformation(): array
    {
        $this->authorize('manageSentinel');
        FetchFluxNodeInformation::run($this->node);

        return ['success', 'Server details refreshed through Flux.'];
    }

    /** @return Toast */
    public function refreshContainers(): array
    {
        $this->authorize('update');
        $count = FetchContainers::run($this->node);
        $label = $count === 1 ? 'container' : 'containers';

        return ['success', "Container inventory refreshed. {$count} {$label} found."];
    }

    /** @return Toast */
    public function deployRevision(string $revisionUuid): array
    {
        $this->authorize('update');
        $revision = NodeWorkloadRevision::query()
            ->with('workload')
            ->where('uuid', $revisionUuid)
            ->whereHas('workload', fn ($query) => $query
                ->where('team_id', $this->node->team_id)
                ->whereHas('nodes', fn ($nodes) => $nodes->whereKey($this->node->id)))
            ->firstOrFail();
        if ($revision->workload->revisions()->latest('id')->value('id') === $revision->id) {
            $revision = PrepareNodeWorkloadRevision::run($revision->workload);
        }
        // Every replica of the workload on this server, one after the other (decision 0042).
        $placements = array_values(array_filter(
            RollOutNodeWorkload::placements($revision->node_workload_id),
            fn (array $placement): bool => $placement[0] === $this->node->id,
        ));
        $deployment = RollOutNodeWorkload::run($revision, $placements, $this->user, 'newer', (string) Str::uuid());

        return match (true) {
            $deployment['operation'] !== null => ['success', 'Workload deployment queued.'],
            $deployment['queued'] => ['info', 'Deployment queued. It starts after the running operation.'],
            default => ['info', 'This workload already has an active operation.'],
        };
    }

    /**
     * Restarts, stops, starts, or removes the container of an application on this server only.
     *
     * @return list<Toast>
     */
    public function manageWorkload(NodeWorkloadAction $action, string $workloadUuid): array
    {
        $this->authorize('update');
        $revision = $this->latestRevision($workloadUuid);
        // Every replica of the workload on this server (decision 0042).
        $instances = $this->node->workloads()->whereKey($revision->node_workload_id)->pluck('node_workload_nodes.instance');
        // One busy replica does not stop the action on the others.
        $failures = [];
        foreach ($instances as $instance) {
            try {
                $operation = CreateLifecycleOperation::run($this->node, $revision, $action, $this->user, instance: (int) $instance);
                ManageNodeWorkloadJob::dispatch($operation->id);
            } catch (Throwable $exception) {
                $failures[] = $exception;
            }
        }
        if ($failures !== [] && count($failures) === $instances->count()) {
            throw $failures[0];
        }
        $toasts = $failures === [] ? [] : [['warning', 'Some replicas on this server were skipped: '.e($failures[0]->getMessage())]];
        $kind = $revision->workload->kindLabel();
        $toasts[] = match ($action) {
            NodeWorkloadAction::STOP => ['info', 'Gracefully stopping '.$kind.'.<br/>It could take a while depending on the '.$kind.'.'],
            NodeWorkloadAction::REMOVE => ['info', 'Removing the '.$kind.' container.'],
            default => ['success', str($action->value)->title().' command queued.'],
        };

        return $toasts;
    }

    /** @return Toast */
    public function saveWorkloadDnsName(string $workloadUuid, string $dnsName): array
    {
        $this->authorize('update');
        $workload = NodeWorkload::query()
            ->where('uuid', $workloadUuid)
            ->where('team_id', $this->node->team_id)
            ->whereHas('nodes', fn ($query) => $query->whereKey($this->node->id))
            ->firstOrFail();
        RenameNodeWorkloadDnsName::run($workload, $dnsName, $this->user, 'dnsNames.'.$workloadUuid);

        return ['success', 'Internal DNS name updated.'];
    }

    /**
     * Moves an application to another server of the cluster. `deployment` holds the route parameters of the log of the
     * move, or null when the application has no project.
     *
     * @return array{toast: Toast, deployment: array{project_uuid: string, environment_uuid: string, workload_uuid: string, deployment_uuid: string}|null}
     */
    public function moveWorkload(string $workloadUuid, mixed $targetUuid): array
    {
        $this->authorize('update');
        if (! is_string($targetUuid) || $targetUuid === '') {
            throw ValidationException::withMessages(['moveTargets.'.$workloadUuid => 'The target server field is required.']);
        }
        $target = Node::query()
            ->where('uuid', $targetUuid)
            ->where('team_id', $this->node->team_id)
            ->where('node_cluster_id', $this->node->node_cluster_id)
            ->whereKeyNot($this->node->id)
            ->firstOrFail();
        $operation = CreateMoveOperation::run($this->node, $target, $this->latestRevision($workloadUuid), $this->user);
        MoveNodeWorkloadJob::dispatch($operation->id);

        $workload = $operation->workload;
        $project = $workload?->project()->value('uuid');
        $environment = $workload?->environment()->value('uuid');

        return [
            'toast' => ['success', data_get($operation->result, 'stateful') || $workload?->hasVolumesWithData()
                ? 'Workload move queued. Coolify copies the volumes first; the '.$workload?->kindLabel().' is stopped only for the final copy.'
                : 'Workload move queued. The source stays active until the target is ready.'],
            // Like the Move of the application page: open the log of the move.
            'deployment' => $project === null || $environment === null ? null : [
                'project_uuid' => $project,
                'environment_uuid' => $environment,
                'workload_uuid' => $workload->uuid,
                'deployment_uuid' => $operation->uuid,
            ],
        ];
    }

    /** @return Toast */
    public function testFluxConnection(): array
    {
        $this->authorize('manageSentinel');
        $result = PingFluxConnection::run($this->node);

        return ['success', e(sprintf(
            'Flux connection test succeeded. Sentinel %s responded in %s ms.',
            data_get($result, 'sentinel_version', 'unknown'),
            data_get($result, 'latency_ms', 'unknown'),
        ))];
    }

    /** @return Toast */
    public function upgradeSentinel(): array
    {
        $this->authorize('manageSentinel');
        $operation = UpgradeSentinel::make()->start($this->node, $this->user);
        UpgradeNodeSentinelJob::dispatch($operation->id);

        return ['success', 'Sentinel upgrade queued.'];
    }

    /** @return Toast */
    public function restartSentinel(): array
    {
        $this->authorize('manageSentinel');
        $this->node->restartSentinel();

        return ['success', 'Host Sentinel restarted.'];
    }

    /** @return Toast */
    public function installSentinel(): array
    {
        $this->authorize('manageSentinel');
        InstallSentinel::run($this->node);

        return ['success', 'Host Sentinel installed and started.'];
    }

    /** @return Toast */
    public function repairFluxTrust(): array
    {
        $this->authorize('manageSentinel');
        RepairFluxTrust::run($this->node);

        return ['success', 'Sentinel Flux trust repaired.'];
    }

    /** @return Toast */
    public function rotateSentinelToken(): array
    {
        $this->authorize('manageSentinel');
        RotateSentinelToken::run($this->node);

        return ['success', 'Sentinel token rotated. The previous token no longer works.'];
    }

    /**
     * Renews the certificate of the whole instance: only for an instance admin.
     *
     * @return Toast
     */
    public function renewFluxCertificate(): array
    {
        $this->authorize('manageSentinel');
        Gate::forUser($this->user)->authorize('update', instanceSettings());
        RenewFluxCertificate::run(null, true);

        return ['success', 'Flux TLS certificate renewed.'];
    }

    /** @return Toast */
    public function toggleMetrics(): array
    {
        $this->authorize('update');
        $this->node->refresh();
        $enabled = ! $this->node->isMetricsEnabled();
        ConfigureSentinelMetrics::run($this->node, $enabled);
        $this->node->refresh();
        $settings = $this->node->settings ?? [];
        $settings['is_metrics_enabled'] = $enabled;
        $this->node->update(['settings' => $settings]);

        return ['success', $enabled ? 'Metrics enabled. Starting Sentinel.' : 'Metrics disabled. Restarting Sentinel.'];
    }

    private function authorize(string $ability): void
    {
        Gate::forUser($this->user)->authorize($ability, $this->node);
    }

    /** The newest revision of an application of this team that runs on this server. */
    private function latestRevision(string $workloadUuid): NodeWorkloadRevision
    {
        return NodeWorkloadRevision::query()
            ->whereHas('workload', fn ($query) => $query
                ->where('uuid', $workloadUuid)
                ->where('team_id', $this->node->team_id)
                ->whereHas('nodes', fn ($nodes) => $nodes->whereKey($this->node->id)))
            ->latest('id')
            ->firstOrFail();
    }
}
