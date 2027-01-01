<?php

namespace App\Livewire\Node;

use App\Actions\Node\DeleteNode;
use App\Enums\NodeWorkloadAction;
use App\Models\Node;
use App\Models\NodeWorkload;
use App\Support\NodeGeneralData;
use App\Support\NodeOrphanVolumes;
use App\Support\NodePageActions;
use App\Support\NodeSentinelStatus;
use App\Support\NodeWorkloadRows;
use Carbon\CarbonImmutable;
use DomainException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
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
        $form = NodeGeneralData::formValues($this->node);
        $this->connection = $form['connection'];
        $this->imageCleanup = $form['imageCleanup'];
        $this->gpuEnabled = $form['gpuEnabled'];
        $this->buildLimits = $form['buildLimits'];
        $this->section = $this->resolveSection($section);
        $this->loadSectionData();
    }

    public function saveGpu(): void
    {
        $this->runAction(fn (NodePageActions $actions): array => $actions->saveGpu($this->gpuEnabled));
    }

    public function saveBuildLimits(): void
    {
        if ($this->runAction(fn (NodePageActions $actions): array => $actions->saveBuildLimits($this->buildLimits))) {
            $this->buildLimits = NodeGeneralData::formValues($this->node)['buildLimits'];
        }
    }

    public function saveImageCleanup(): void
    {
        $this->runAction(fn (NodePageActions $actions): array => $actions->saveImageCleanup($this->imageCleanup));
    }

    public function cleanupImages(): void
    {
        $this->runAction(fn (NodePageActions $actions): array => $actions->cleanupImages());
    }

    public function saveConnection(): void
    {
        [$type, $message] = $this->actions()->saveConnection($this->connection);
        $this->dispatch($type, $message);
    }

    public function installSentinel(): void
    {
        if ($this->runAction(fn (NodePageActions $actions): array => $actions->installSentinel())) {
            $this->watchFluxConnection();
        }
    }

    public function upgradeSentinel(): void
    {
        $this->authorize('manageSentinel', $this->node);

        $this->runAction(fn (NodePageActions $actions): array => $actions->upgradeSentinel());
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
        if ($this->runAction(fn (NodePageActions $actions): array => $actions->restartSentinel())) {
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
        $this->runAction(fn (NodePageActions $actions): array => $actions->validateNode());
        $this->node->refresh();
        $this->loadSectionData();
    }

    public function refreshInformation(): void
    {
        $this->runAction(fn (NodePageActions $actions): array => $actions->refreshInformation());
        $this->node->refresh();
        $this->loadSectionData();
    }

    public function refreshContainers(): void
    {
        if ($this->runAction(fn (NodePageActions $actions): array => $actions->refreshContainers())) {
            $this->loadNodeData();
        }
    }

    public function deployRevision(string $revisionUuid): void
    {
        if ($this->runAction(fn (NodePageActions $actions): array => $actions->deployRevision($revisionUuid))) {
            $this->loadNodeData();
        }
    }

    /**
     * The confirmation modals of each row call it with the workload uuid.
     */
    public function manageWorkload(string $actionValue, string $workloadUuid): void
    {
        try {
            foreach ($this->actions()->manageWorkload(NodeWorkloadAction::from($actionValue), $workloadUuid) as [$type, $message]) {
                $this->dispatch($type, $message);
            }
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
        try {
            [$type, $message] = $this->actions()->saveWorkloadDnsName($workloadUuid, (string) ($this->dnsNames[$workloadUuid] ?? ''));
            $this->loadNodeData();
            $this->dispatch('close-modal');
            $this->dispatch($type, $message);
        } catch (ValidationException $exception) {
            throw $exception;
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function moveWorkload(string $workloadUuid): void
    {
        try {
            $move = $this->actions()->moveWorkload($workloadUuid, $this->moveTargets[$workloadUuid] ?? null);
            $this->dispatch('close-modal');
            if ($move['deployment'] !== null) {
                redirectRoute($this, 'project.cluster-application.deployment.show', $move['deployment']);

                return;
            }
            [$type, $message] = $move['toast'];
            $this->dispatch($type, $message);
            $this->loadNodeData();
        } catch (ValidationException $exception) {
            throw $exception;
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function testFluxConnection(): void
    {
        $this->runAction(fn (NodePageActions $actions): array => $actions->testFluxConnection());
    }

    public function repairFluxTrust(): void
    {
        if ($this->runAction(fn (NodePageActions $actions): array => $actions->repairFluxTrust())) {
            $this->watchFluxConnection();
        }
    }

    public function rotateSentinelToken(): void
    {
        $this->authorize('manageSentinel', $this->node);
        if ($this->runAction(fn (NodePageActions $actions): array => $actions->rotateSentinelToken())) {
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
        return NodeSentinelStatus::fluxCertificateValidUntil();
    }

    public function renewFluxCertificate(): void
    {
        if ($this->runAction(fn (NodePageActions $actions): array => $actions->renewFluxCertificate())) {
            unset($this->fluxCertificateValidUntil);
        }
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
            'workloads' => ['workloadRows' => NodeWorkloadRows::for($this->node)],
            'containers' => ['orphanVolumes' => NodeOrphanVolumes::for($this->node)],
            'general' => [
                'overviewDetails' => NodeGeneralData::overview($this->node),
                'lastImageCleanup' => NodeGeneralData::lastImageCleanup($this->node),
                'manyBuildSlots' => NodeGeneralData::hasManyBuildSlots(),
            ],
            'sentinel' => ['sentinel' => NodeSentinelStatus::describe($this->node, $this->fluxConnection, $this->sentinelRelease, $this->sentinelUpgrade)],
            'danger' => ['volumeData' => DeleteNode::dataOn($this->node)],
            default => [],
        });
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
        ['connection' => $this->fluxConnection, 'release' => $this->sentinelRelease, 'upgrade' => $this->sentinelUpgrade] = NodeSentinelStatus::read($this->node);
    }

    private function watchFluxConnection(): void
    {
        $this->node->refresh();
        $this->loadFluxConnection();
        $this->fluxConnectionPolls = NodeSentinelStatus::CONNECTION_POLLS;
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

    private function actions(): NodePageActions
    {
        return new NodePageActions($this->node, auth()->user());
    }

    /**
     * Runs an action that answers one toast. An error shows as a toast too.
     *
     * @param  callable(NodePageActions): array{0: string, 1: string}  $action
     * @return bool Whether the action ran without an error.
     */
    private function runAction(callable $action): bool
    {
        try {
            [$type, $message] = $action($this->actions());
            $this->dispatch($type, $message);

            return true;
        } catch (\Throwable $e) {
            handleError($e, $this);

            return false;
        }
    }
}
