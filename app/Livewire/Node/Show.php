<?php

namespace App\Livewire\Node;

use App\Actions\Node\CleanupNodeImages;
use App\Actions\Node\CreateLifecycleOperation;
use App\Actions\Node\CreateMoveOperation;
use App\Actions\Node\DeleteNode;
use App\Actions\Node\DetermineWorkloadState;
use App\Actions\Node\FetchContainers;
use App\Actions\Node\FetchLatestSentinelRelease;
use App\Actions\Node\InstallSentinel;
use App\Actions\Node\PrepareNodeWorkloadRevision;
use App\Actions\Node\QueueNodeClusterNetworkRevision;
use App\Actions\Node\ReadImageArchitectures;
use App\Actions\Node\RepairFluxTrust;
use App\Actions\Node\RollOutNodeWorkload;
use App\Actions\Node\RotateSentinelToken;
use App\Actions\Node\SetNodeBuildLimits;
use App\Actions\Node\UpgradeSentinel;
use App\Actions\Node\ValidateNode;
use App\Actions\Sentinel\FetchFluxNodeInformation;
use App\Actions\Sentinel\PingFluxConnection;
use App\Actions\Sentinel\RenewFluxCertificate;
use App\Enums\NodeOperationStatus;
use App\Enums\NodeWorkloadAction;
use App\Enums\NodeWorkloadState;
use App\Jobs\ManageNodeWorkloadJob;
use App\Jobs\MoveNodeWorkloadJob;
use App\Jobs\UpgradeNodeSentinelJob;
use App\Models\FluxCertificate;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeOperation;
use App\Models\NodeVolume;
use App\Models\NodeVolumeCopy;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use App\Rules\ValidServerIp;
use App\Support\CpuArchitecture;
use Carbon\CarbonImmutable;
use DomainException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Illuminate\View\View;
use Livewire\Attributes\Computed;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;

    /** @var list<string> */
    private const SECTIONS = ['general', 'workloads', 'containers', 'sentinel', 'danger'];

    /** With a poll every 3 seconds, the section follows a Sentinel reconnect for 30 seconds. */
    private const FLUX_CONNECTION_POLLS = 10;

    public Node $node;

    public array $connection = [];

    #[Locked]
    public string $section = 'general';

    /** @var array<string, mixed>|null */
    public ?array $fluxConnection = null;

    /** @var array{version: string, digest: string, image: string}|null */
    #[Locked]
    public ?array $sentinelRelease = null;

    /** @var array{uuid: string, status: string, version: ?string, error: ?string, updated_at: ?string}|null */
    #[Locked]
    public ?array $sentinelUpgrade = null;

    /** Polls left for the connection state after an action that makes Sentinel reconnect. */
    #[Locked]
    public int $fluxConnectionPolls = 0;

    /** @var array<string, string> */
    public array $dnsNames = [];

    /** @var array<string, string> */
    public array $moveTargets = [];

    /** @var array{frequency: string, threshold: int} The image cleanup settings (decision 0027). */
    public array $imageCleanup = ['frequency' => '0 0 * * *', 'threshold' => 80];

    public bool $gpuEnabled = false;

    /** @var array{concurrent_builds: int, memory_limit_gb: ?float, cpu_limit: ?float, cache_gb: ?int} The build slots and BuildKit limits (decision 0035). */
    public array $buildLimits = ['concurrent_builds' => 1, 'memory_limit_gb' => null, 'cpu_limit' => null, 'cache_gb' => null];

    public function mount(string $node_uuid, ?string $section = null): void
    {
        abort_unless(nodesInUse(), 404);
        $this->node = Node::query()
            ->where('uuid', $node_uuid)
            ->where('team_id', currentTeam()->id)
            ->firstOrFail();
        $this->authorize('view', $this->node);
        $this->connection = $this->node->only(['name', 'description', 'ip', 'user', 'port']);
        $this->connection['settings'] = array_replace([
            'connection_timeout' => 10,
            'server_timezone' => 'UTC',
            'wildcard_domain' => null,
        ], $this->node->settings ?? []);
        $this->imageCleanup = [
            'frequency' => (string) $this->node->image_cleanup_frequency,
            'threshold' => (int) $this->node->image_cleanup_threshold,
        ];
        $this->gpuEnabled = (bool) $this->node->is_gpu_enabled;
        $this->buildLimits = SetNodeBuildLimits::values($this->node);
        $this->section = $this->resolveSection($section);
        $this->loadSectionData();
    }

    /**
     * Allows GPU workloads on the server (decision 0032). A CDI device gives a container device
     * nodes and driver files of the host, so only a team admin turns it on.
     */
    public function saveGpu(): void
    {
        try {
            $this->authorize('update', $this->node);
            $this->node->update(['is_gpu_enabled' => $this->gpuEnabled]);
            $this->dispatch('success', $this->gpuEnabled ? 'GPU workloads are allowed on this server.' : 'GPU workloads are not allowed on this server. Running GPU containers keep running until their next deploy.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    /** Only a team admin changes the build slots and the BuildKit limits (NodePolicy::update). */
    public function saveBuildLimits(): void
    {
        try {
            $this->authorize('update', $this->node);
            $this->node = SetNodeBuildLimits::run($this->node, $this->buildLimits, auth()->user());
            $this->buildLimits = SetNodeBuildLimits::values($this->node);
            $this->dispatch('success', 'Build settings saved.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function saveImageCleanup(): void
    {
        try {
            $this->authorize('update', $this->node);
            $validated = Validator::make(['imageCleanup' => $this->imageCleanup], [
                'imageCleanup.frequency' => ['required', 'string', 'max:100'],
                'imageCleanup.threshold' => ['required', 'integer', 'min:1', 'max:100'],
            ])->validate()['imageCleanup'];
            if (! validate_cron_expression($validated['frequency'])) {
                throw new \RuntimeException('The image cleanup frequency is not a valid cron expression.');
            }
            $this->node->update([
                'image_cleanup_frequency' => $validated['frequency'],
                'image_cleanup_threshold' => (int) $validated['threshold'],
            ]);
            $this->dispatch('success', 'Image cleanup settings saved.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    /** Queues an image cleanup now. It waits while a build or a deploy runs on the server. */
    public function cleanupImages(): void
    {
        try {
            $this->authorize('update', $this->node);
            $operation = CleanupNodeImages::start($this->node, auth()->user(), 'manual');
            $this->dispatch('success', $operation->wasRecentlyCreated ? 'Image cleanup queued.' : 'An image cleanup is already queued or running.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function saveConnection(): void
    {
        $this->authorize('update', $this->node);
        $validated = Validator::make(['connection' => $this->connection], [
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
        $this->dispatch('success', 'Connection settings saved.');
    }

    public function installSentinel(): void
    {
        if ($this->runAction(fn () => InstallSentinel::run($this->node), 'Host Sentinel installed and started.')) {
            $this->watchFluxConnection();
        }
    }

    public function upgradeSentinel(): void
    {
        $this->authorize('manageSentinel', $this->node);

        try {
            $operation = UpgradeSentinel::make()->start($this->node, auth()->user());
            UpgradeNodeSentinelJob::dispatch($operation->id);
            $this->dispatch('success', 'Sentinel upgrade queued.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
        $this->loadFluxConnection();
    }

    public function pollSentinelUpgrade(): void
    {
        $this->authorize('view', $this->node);
        $this->node->refresh();
        $this->loadFluxConnection();
    }

    public function restartSentinel(): void
    {
        if ($this->runAction(fn () => $this->node->restartSentinel(), 'Host Sentinel restarted.')) {
            $this->watchFluxConnection();
        }
    }

    /** Sentinel reconnects a few seconds after a restart, so the section reads the state again for a short time. */
    public function pollFluxConnection(): void
    {
        $this->authorize('view', $this->node);
        $this->fluxConnectionPolls = max(0, $this->fluxConnectionPolls - 1);
        $this->node->refresh();
        $this->loadFluxConnection();
    }

    public function validateNode(): void
    {
        $this->runAction(fn () => ValidateNode::run($this->node), 'Server validation completed.');
        $this->node->refresh();
        $this->loadSectionData();
    }

    public function refreshInformation(): void
    {
        $this->runAction(fn () => FetchFluxNodeInformation::run($this->node), 'Server details refreshed through Flux.');
        $this->node->refresh();
        $this->loadSectionData();
    }

    public function refreshContainers(): void
    {
        try {
            $this->authorize('update', $this->node);
            $count = FetchContainers::run($this->node);
            $this->loadNodeData();
            $label = $count === 1 ? 'container' : 'containers';
            $this->dispatch('success', "Container inventory refreshed. {$count} {$label} found.");
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function deployRevision(string $revisionUuid): void
    {
        try {
            $this->authorize('update', $this->node);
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
            $deployment = RollOutNodeWorkload::run($revision, $placements, auth()->user(), 'newer', (string) Str::uuid());
            if ($deployment['operation'] !== null) {
                $this->dispatch('success', 'Workload deployment queued.');
            } elseif ($deployment['queued']) {
                $this->dispatch('info', 'Deployment queued. It starts after the running operation.');
            } else {
                $this->dispatch('info', 'This workload already has an active operation.');
            }
            $this->loadNodeData();
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    /**
     * Restarts, stops, starts, or removes the container of an application on this server only.
     * The confirmation modals of each row call it with the workload uuid.
     */
    public function manageWorkload(string $actionValue, string $workloadUuid): void
    {
        try {
            $this->authorize('update', $this->node);
            $action = NodeWorkloadAction::from($actionValue);
            $revision = NodeWorkloadRevision::query()
                ->whereHas('workload', fn ($query) => $query
                    ->where('uuid', $workloadUuid)
                    ->where('team_id', $this->node->team_id)
                    ->whereHas('nodes', fn ($nodes) => $nodes->whereKey($this->node->id)))
                ->latest('id')
                ->firstOrFail();
            // Every replica of the workload on this server (decision 0042).
            $instances = $this->node->workloads()->whereKey($revision->node_workload_id)->pluck('node_workload_nodes.instance');
            // One busy replica does not stop the action on the others.
            $failures = [];
            foreach ($instances as $instance) {
                try {
                    $operation = CreateLifecycleOperation::run($this->node, $revision, $action, auth()->user(), instance: (int) $instance);
                    ManageNodeWorkloadJob::dispatch($operation->id);
                } catch (\Throwable $exception) {
                    $failures[] = $exception;
                }
            }
            if ($failures !== [] && count($failures) === $instances->count()) {
                throw $failures[0];
            }
            if ($failures !== []) {
                $this->dispatch('warning', 'Some replicas on this server were skipped: '.$failures[0]->getMessage());
            }
            $kind = $revision->workload->kindLabel();
            match ($action) {
                NodeWorkloadAction::STOP => $this->dispatch('info', 'Gracefully stopping '.$kind.'.<br/>It could take a while depending on the '.$kind.'.'),
                NodeWorkloadAction::REMOVE => $this->dispatch('info', 'Removing the '.$kind.' container.'),
                default => $this->dispatch('success', str($action->value)->title().' command queued.'),
            };
            $this->loadNodeData();
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function refreshWorkloads(): void
    {
        $this->authorize('view', $this->node);
        $this->loadNodeData();
        $this->dispatch('info', 'Application state refreshed.');
    }

    public function saveWorkloadDnsName(string $workloadUuid): void
    {
        $field = 'dnsNames.'.$workloadUuid;

        try {
            $this->authorize('update', $this->node);
            $this->dnsNames[$workloadUuid] = strtolower(trim($this->dnsNames[$workloadUuid] ?? ''));
            $this->validate([
                $field => ['required', 'string', 'max:63', 'regex:/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/'],
            ], [
                $field.'.regex' => 'Use lowercase letters, numbers, and hyphens. Do not start or end with a hyphen.',
            ]);

            $workload = DB::transaction(function () use ($field, $workloadUuid): ?NodeWorkload {
                // Serializes DNS name allocation per cluster so concurrent renames cannot both pass the collision check.
                if ($this->node->node_cluster_id !== null) {
                    NodeCluster::query()->whereKey($this->node->node_cluster_id)->lockForUpdate()->first();
                }
                $workload = NodeWorkload::query()
                    ->where('uuid', $workloadUuid)
                    ->where('team_id', $this->node->team_id)
                    ->whereHas('nodes', fn ($query) => $query->whereKey($this->node->id))
                    ->lockForUpdate()
                    ->firstOrFail();
                $dnsName = $this->dnsNames[$workloadUuid];
                $hasCollision = $this->node->node_cluster_id !== null
                    && NodeWorkload::query()
                        ->whereKeyNot($workload->id)
                        ->where('internal_dns_name', $dnsName)
                        ->whereHas('nodes', fn ($query) => $query->where('node_cluster_id', $this->node->node_cluster_id))
                        ->exists();
                if ($hasCollision) {
                    throw ValidationException::withMessages([
                        $field => 'This internal DNS name is already in use in this mesh.',
                    ]);
                }

                if ($workload->internal_dns_name === $dnsName) {
                    return null;
                }
                $workload->update(['internal_dns_name' => $dnsName]);

                return $workload;
            });

            // Sentinel reads the name table from the cluster network revision, so no redeploy is needed.
            if ($workload !== null) {
                NodeCluster::query()
                    ->whereKey($workload->clusterIds())
                    ->get()
                    ->each(fn (NodeCluster $cluster) => QueueNodeClusterNetworkRevision::run($cluster, auth()->user()));
            }

            $this->loadNodeData();
            $this->dispatch('close-modal');
            $this->dispatch('success', 'Internal DNS name updated.');
        } catch (ValidationException $exception) {
            throw $exception;
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function moveWorkload(string $workloadUuid): void
    {
        try {
            $this->authorize('update', $this->node);
            $field = 'moveTargets.'.$workloadUuid;
            $this->validate([$field => ['required', 'string']]);
            $target = Node::query()
                ->where('uuid', $this->moveTargets[$workloadUuid])
                ->where('team_id', $this->node->team_id)
                ->where('node_cluster_id', $this->node->node_cluster_id)
                ->whereKeyNot($this->node->id)
                ->firstOrFail();
            $revision = NodeWorkloadRevision::query()
                ->whereHas('workload', fn ($query) => $query
                    ->where('uuid', $workloadUuid)
                    ->where('team_id', $this->node->team_id)
                    ->whereHas('nodes', fn ($nodes) => $nodes->whereKey($this->node->id)))
                ->latest('id')
                ->firstOrFail();
            $operation = CreateMoveOperation::run($this->node, $target, $revision, auth()->user());
            MoveNodeWorkloadJob::dispatch($operation->id);
            $this->dispatch('close-modal');
            // Like the Move of the application page: open the log of the move.
            $workload = $operation->workload;
            $project = $workload?->project()->value('uuid');
            $environment = $workload?->environment()->value('uuid');
            if ($project !== null && $environment !== null) {
                redirectRoute($this, 'project.cluster-application.deployment.show', [
                    'project_uuid' => $project,
                    'environment_uuid' => $environment,
                    'workload_uuid' => $workload->uuid,
                    'deployment_uuid' => $operation->uuid,
                ]);

                return;
            }
            $this->dispatch('success', data_get($operation->result, 'stateful') || $operation->workload?->hasVolumesWithData()
                ? 'Workload move queued. Coolify copies the volumes first; the '.$operation->workload?->kindLabel().' is stopped only for the final copy.'
                : 'Workload move queued. The source stays active until the target is ready.');
            $this->loadNodeData();
        } catch (ValidationException $exception) {
            throw $exception;
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function testFluxConnection(): void
    {
        try {
            $this->authorize('manageSentinel', $this->node);
            $result = PingFluxConnection::run($this->node);
            $this->dispatch('success', sprintf(
                'Flux connection test succeeded. Sentinel %s responded in %s ms.',
                data_get($result, 'sentinel_version', 'unknown'),
                data_get($result, 'latency_ms', 'unknown'),
            ));
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function repairFluxTrust(): void
    {
        if ($this->runAction(fn () => RepairFluxTrust::run($this->node), 'Sentinel Flux trust repaired.')) {
            $this->watchFluxConnection();
        }
    }

    public function rotateSentinelToken(): void
    {
        $this->authorize('manageSentinel', $this->node);
        if ($this->runAction(fn () => RotateSentinelToken::run($this->node), 'Sentinel token rotated. The previous token no longer works.')) {
            $this->watchFluxConnection();
        }
    }

    public function deleteNode(mixed $password = null): bool|string
    {
        return $this->deleteServer($password, force: false);
    }

    /** Deletes a Node that still holds volume data, for a server that is gone for good. */
    public function forceDeleteNode(mixed $password = null): bool|string
    {
        return $this->deleteServer($password, force: true);
    }

    /** The expiry of the instance-wide Flux certificate. The view reads it only for instance admins. */
    #[Computed]
    public function fluxCertificateValidUntil(): ?CarbonImmutable
    {
        return FluxCertificate::query()->where('state', 'active')->value('valid_until');
    }

    public function renewFluxCertificate(): void
    {
        $this->runAction(function (): void {
            $this->authorize('update', instanceSettings());
            RenewFluxCertificate::run(null, true);
            unset($this->fluxCertificateValidUntil);
        }, 'Flux TLS certificate renewed.');
    }

    public function refreshFluxConnection(): void
    {
        $this->authorize('view', $this->node);
        $this->loadFluxConnection();
        $this->dispatch('info', 'Flux connection state refreshed.');
    }

    public function render(): View
    {
        return view('livewire.node.show', match ($this->section) {
            'workloads' => $this->workloadsViewData(),
            'containers' => ['orphanVolumes' => $this->orphanVolumes()],
            'general' => [
                'lastImageCleanup' => $this->node->operations()->where('command_type', CleanupNodeImages::COMMAND_TYPE)->latest('id')->first(),
                // Each running build holds a queue worker; a self-hosted Horizon has 4 by default (decision 0035).
                'manyBuildSlots' => (int) Node::query()->sum('concurrent_builds') >= 3,
            ],
            'danger' => ['volumeData' => DeleteNode::dataOn($this->node)],
            default => [],
        });
    }

    /**
     * Coolify volumes on this server that no volume or retained copy of this team owns here, for
     * example after an application was deleted without its volumes. Coolify never deletes them.
     *
     * @return list<string>
     */
    private function orphanVolumes(): array
    {
        $names = collect($this->node->volume_inventory ?? [])
            ->filter(fn ($name): bool => is_string($name) && str_starts_with($name, NodeVolume::PODMAN_PREFIX));
        if ($names->isEmpty()) {
            return [];
        }
        $uuids = $names->map(fn (string $name): string => substr($name, strlen(NodeVolume::PODMAN_PREFIX)))->values()->all();
        $known = NodeVolume::query()
            ->where('team_id', $this->node->team_id)
            ->whereIn('uuid', $uuids)
            ->where(fn ($query) => $query
                ->where('node_id', $this->node->id)
                ->orWhereHas('copies', fn ($copies) => $copies->where('node_id', $this->node->id)->whereNull('podman_name')))
            ->pluck('uuid')
            ->map(fn (string $uuid): string => NodeVolume::PODMAN_PREFIX.$uuid)
            // The old data of a restore on this server keeps its own name (decision 0009).
            ->merge(NodeVolumeCopy::query()
                ->where('node_id', $this->node->id)
                ->whereIn('podman_name', $names->all())
                ->whereHas('volume', fn ($volumes) => $volumes->where('team_id', $this->node->team_id))
                ->pluck('podman_name'))
            ->all();

        return $names->diff($known)->sort()->values()->all();
    }

    /**
     * Builds the Applications rows with a fixed number of queries, however many applications run here.
     *
     * @return array{workloadRows: list<array<string, mixed>>}
     */
    private function workloadsViewData(): array
    {
        $workloads = $this->node->workloads()
            ->where('node_workloads.team_id', $this->node->team_id)
            ->with([
                'environment.project',
                'revisions' => fn ($query) => $query->latest('id')->limit(1),
                'containers' => fn ($query) => $query->where('node_id', $this->node->id)->where('is_managed', true),
            ])
            ->orderBy('node_workloads.name')
            ->get()
            // One row for each application, also when the server runs more than one replica of it (decision 0042).
            ->unique('id')
            ->values();
        $latestOperations = $workloads->isEmpty() ? collect() : NodeOperation::query()
            ->whereIn('id', NodeOperation::query()
                ->selectRaw('max(id)')
                ->where('node_id', $this->node->id)
                ->whereIn('node_workload_id', $workloads->modelKeys())
                ->groupBy('node_workload_id'))
            ->get()
            ->keyBy('node_workload_id');
        // The applications of a Node run in its cluster, so one lookup serves the links of every row.
        $cluster = $this->node->cluster;
        $domainCertificates = $cluster !== null && $workloads->contains(fn (NodeWorkload $workload): bool => filled($workload->domains)) && $cluster->supportsIngressTls()
            ? $cluster->ingressCertificates()
            : [];

        $workloadRows = $workloads->map(function (NodeWorkload $workload) use ($latestOperations, $domainCertificates): array {
            $state = DetermineWorkloadState::make()->fromInventory(
                $this->node,
                fn () => $workload->revisions->first(),
                fn () => $workload->containers,
                $workload->isRunning(),
            );
            $project = $workload->environment?->project;
            $routeParameters = $project ? [
                'project_uuid' => $project->uuid,
                'environment_uuid' => $workload->environment->uuid,
                'workload_uuid' => $workload->uuid,
            ] : null;

            return [
                'workload' => $workload,
                'domainCertificates' => collect($domainCertificates)->only($workload->domains ?? [])->all(),
                'revision' => $workload->revisions->first(),
                'status' => str($state->value)->title()->toString(),
                'statusType' => $state->badgeType(),
                'isRunning' => in_array($state, [NodeWorkloadState::RUNNING, NodeWorkloadState::RESTARTING], true),
                'containerPresent' => $workload->containers->isNotEmpty(),
                'href' => $routeParameters ? route('project.cluster-application.show', $routeParameters) : null,
                'lastActivity' => $this->lastActivity($latestOperations->get($workload->id), $routeParameters),
            ];
        })->values()->all();

        $moveTargets = $this->node->node_cluster_id === null ? collect() : Node::query()
            ->where('team_id', $this->node->team_id)
            ->where('node_cluster_id', $this->node->node_cluster_id)
            ->whereKeyNot($this->node->id)
            ->orderBy('name')
            ->get(['id', 'uuid', 'name', 'metadata']);
        // Each application lists the targets of the CPU architectures of its image (decision 0020).
        // The architectures are cached, but each row reads its build or registry credential.
        $workloadRows = array_map(function (array $row) use ($moveTargets): array {
            $architectures = $moveTargets->isEmpty() || $row['revision'] === null ? null : ReadImageArchitectures::forRevision($row['revision']);

            return [...$row, 'moveTargetOptions' => $moveTargets->map(fn (Node $target): array => CpuArchitecture::nodeOption($target, $architectures))->all()];
        }, $workloadRows);

        return compact('workloadRows');
    }

    /**
     * @param  array{project_uuid: string, environment_uuid: string, workload_uuid: string}|null  $routeParameters
     * @return array{text: string, tone: string, time: string, timestamp: string, href: ?string}|null
     */
    private function lastActivity(?NodeOperation $operation, ?array $routeParameters): ?array
    {
        if ($operation === null) {
            return null;
        }
        $summary = $operation->activitySummary();

        return [
            'text' => $summary['text'],
            'tone' => $summary['tone'],
            'time' => $summary['at']->diffForHumans(),
            'timestamp' => $summary['at']->toIso8601String(),
            'href' => match (true) {
                $operation->isDeployment() && $routeParameters !== null => route(
                    'project.cluster-application.deployment.show',
                    [...$routeParameters, 'deployment_uuid' => $operation->uuid],
                ),
                $operation->status === NodeOperationStatus::UNCERTAIN => route('node.activity', ['node_uuid' => $this->node->uuid]),
                default => null,
            },
        ];
    }

    private function deleteServer(mixed $password, bool $force): bool|string
    {
        $this->authorize('delete', $this->node);
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        try {
            DeleteNode::run($this->node, auth()->user(), $force);
        } catch (DomainException $exception) {
            $this->dispatch('error', $exception->getMessage());

            return true;
        } catch (\Throwable $e) {
            handleError($e, $this);

            return true;
        }

        $this->redirectRoute('server.index', navigate: true);

        return true;
    }

    private function resolveSection(?string $section): string
    {
        $section ??= match (request()->route()?->getName()) {
            'node.workloads' => 'workloads',
            'node.containers' => 'containers',
            'node.sentinel' => 'sentinel',
            'node.danger' => 'danger',
            default => 'general',
        };

        return in_array($section, self::SECTIONS, true) ? $section : 'general';
    }

    /**
     * Load only the data that the current section renders.
     */
    private function loadSectionData(): void
    {
        match ($this->section) {
            'workloads' => $this->loadNodeData(),
            'containers' => $this->node->load('containers'),
            'sentinel' => $this->loadFluxConnection(),
            default => $this->node->load('cluster'),
        };
    }

    private function loadFluxConnection(): void
    {
        $this->fluxConnection = Cache::get($this->node->cacheKey());
        $this->sentinelRelease = FetchLatestSentinelRelease::run();
        $operation = $this->node->operations()
            ->where('command_type', UpgradeSentinel::COMMAND_TYPE)
            ->latest('id')
            ->first();
        $this->sentinelUpgrade = $operation === null ? null : [
            'uuid' => $operation->uuid,
            'status' => $operation->status->value,
            'version' => data_get($operation->request, 'version'),
            'error' => $operation->error,
            'updated_at' => $operation->updated_at?->toIso8601String(),
        ];
    }

    private function watchFluxConnection(): void
    {
        $this->node->refresh();
        $this->loadFluxConnection();
        $this->fluxConnectionPolls = self::FLUX_CONNECTION_POLLS;
    }

    private function loadNodeData(): void
    {
        if ($this->section === 'containers') {
            $this->node->load('containers');

            return;
        }
        if ($this->section !== 'workloads') {
            return;
        }

        // Rows are built in render(). Only the editable form state is kept here.
        $workloads = $this->node->workloads()
            ->where('node_workloads.team_id', $this->node->team_id)
            ->get(['node_workloads.id', 'node_workloads.uuid', 'node_workloads.internal_dns_name'])
            ->unique('id');
        $this->dnsNames = $workloads
            ->mapWithKeys(fn (NodeWorkload $workload): array => [$workload->uuid => $workload->internal_dns_name ?? ''])
            ->all();
        foreach ($workloads as $workload) {
            $this->moveTargets[$workload->uuid] ??= '';
        }
    }

    /** Whether the action ran without an error. */
    private function runAction(callable $action, string $message): bool
    {
        try {
            $this->authorize('manageSentinel', $this->node);
            $action();
            $this->dispatch('success', $message);

            return true;
        } catch (\Throwable $e) {
            handleError($e, $this);

            return false;
        }
    }
}
