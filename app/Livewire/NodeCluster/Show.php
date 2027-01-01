<?php

namespace App\Livewire\NodeCluster;

use App\Models\NodeCluster;
use App\Support\ClusterPageActions;
use App\Support\ClusterPageData;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\View\View;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Url;
use Livewire\Component;

/**
 * The cluster pages. ClusterPageData has what they show and ClusterPageActions what they do, also for the Svelte pages
 * (App\Http\Controllers\Web\Cluster\ClusterPageController). A ValidationException of an action shows on the fields.
 */
class Show extends Component
{
    use AuthorizesRequests;

    private const SECTIONS_BY_ROUTE = [
        'node-cluster.show' => 'general',
        'node-cluster.resources' => 'resources',
        'node-cluster.nodes' => 'nodes',
        'node-cluster.firewall' => 'firewall',
        'node-cluster.advanced' => 'advanced',
        'node-cluster.delete' => 'danger',
    ];

    public NodeCluster $cluster;

    #[Locked]
    public string $section = 'general';

    /** When this page queued a Sentinel upgrade. The upgrade log polls until the first operation of the job exists. */
    #[Locked]
    public ?int $sentinelUpgradeQueuedAt = null;

    #[Url(as: 'search', except: '')]
    public string $resourceSearch = '';

    public string $name = '';

    public string $description = '';

    public string $cidr = '';

    public string $wireguardInterface = 'coolify0';

    public int $wireguardPort = 51820;

    public int $cpuPressureThreshold = 95;

    public int $memoryPressureThreshold = 90;

    public int $diskPressureThreshold = 90;

    public int $resourceStaleAfterMinutes = 5;

    public int $failoverDelaySeconds = 120;

    public bool $isFailoverPaused = false;

    /** `local` or `external`. */
    public string $imageStorage = '';

    public string $imageRepository = '';

    public string $imageRegistryCredentialUuid = '';

    public string $nodeUuid = '';

    public string $firewallSourceUuid = '';

    public string $firewallDestinationUuid = '';

    public string $firewallProtocol = 'tcp';

    public int $firewallPort = 80;

    public function mount(string $cluster_uuid): void
    {
        abort_unless(nodesInUse(), 404);
        $this->cluster = NodeCluster::query()->where('team_id', currentTeam()->id)->where('uuid', $cluster_uuid)->firstOrFail();
        $this->authorize('view', $this->cluster);
        $this->section = self::SECTIONS_BY_ROUTE[request()->route()?->getName()] ?? 'general';
        $this->fillFromCluster();
    }

    public function saveSettings(): void
    {
        $this->saveForm($this->actions()->saveSettings($this->formInput()));
    }

    public function savePressurePolicy(): void
    {
        $this->saveForm($this->actions()->savePressurePolicy($this->formInput()));
    }

    public function saveFailover(): void
    {
        $this->saveForm($this->actions()->saveFailover($this->formInput()));
    }

    public function saveImageStorage(): void
    {
        $this->saveForm($this->actions()->saveImageStorage($this->formInput()));
    }

    public function assignNode(): void
    {
        $toast = $this->actions()->assignNode($this->nodeUuid);
        $this->resetErrorBag();
        if ($toast[0] === 'success') {
            $this->reset('nodeUuid');
            $this->dispatch('close-modal');
        }
        $this->dispatch(...$toast);
    }

    public function removeNode(string $nodeUuid): void
    {
        $this->dispatch(...$this->actions()->removeNode($nodeUuid));
    }

    /**
     * The confirmation dialog sends its arguments as text ("false").
     */
    public function setIngress(string $nodeUuid, bool|string $enabled): void
    {
        $this->dispatch(...$this->actions()->setIngress($nodeUuid, filter_var($enabled, FILTER_VALIDATE_BOOLEAN)));
    }

    public function makeTlsIssuer(string $nodeUuid): void
    {
        $this->dispatch(...$this->actions()->makeTlsIssuer($nodeUuid));
    }

    public function setBuilder(string $nodeUuid, bool $enabled): void
    {
        $this->dispatch(...$this->actions()->setBuilder($nodeUuid, $enabled));
    }

    public function deleteCluster(mixed $password = null): bool|string
    {
        $this->authorize('delete', $this->cluster);
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }
        $error = $this->actions()->delete();
        if ($error !== null) {
            $this->dispatch('error', $error);

            return true;
        }
        $this->redirectRoute('server.index', navigate: true);

        return true;
    }

    /**
     * Clears the destination when it is the newly selected source application.
     */
    public function updatedFirewallSourceUuid(string $value): void
    {
        if ($value === 'workload:'.$this->firewallDestinationUuid) {
            $this->reset('firewallDestinationUuid');
        }
    }

    public function addFirewallRule(): void
    {
        $result = $this->actions()->addFirewallRule($this->only(['firewallSourceUuid', 'firewallDestinationUuid', 'firewallProtocol', 'firewallPort']));
        $this->resetErrorBag();
        $this->showNewFirewallRule($result);
        $this->reset('firewallSourceUuid', 'firewallDestinationUuid');
        $this->dispatch('close-modal');
    }

    /** @return array{uuid: string, sourceType: string, sourceUuid: string, destinationUuid: string, protocol: string, port: int} */
    public function createFirewallRule(string $sourceType, string $sourceUuid, string $destinationUuid, string $protocol, int $port): array
    {
        $result = $this->actions()->createFirewallRule($sourceType, $sourceUuid, $destinationUuid, $protocol, $port);
        $this->showNewFirewallRule($result);

        return $result['rule'];
    }

    public function removeFirewallRule(string $ruleUuid): void
    {
        $toast = $this->actions()->removeFirewallRule($ruleUuid);
        $this->dispatchFirewallRulesChanged();
        $this->dispatch(...$toast);
    }

    public function reconcileNetwork(): void
    {
        $this->dispatch(...$this->actions()->reconcileNetwork());
    }

    public function repairNetwork(): void
    {
        $this->dispatch(...$this->actions()->repairNetwork());
    }

    public function upgradeClusterSentinel(): void
    {
        $toast = $this->actions()->upgradeSentinel();
        if ($toast[0] === 'success') {
            $this->sentinelUpgradeQueuedAt = now()->getTimestamp();
        }
        $this->dispatch(...$toast);
    }

    public function rotateIngressTlsKey(): void
    {
        $this->dispatch(...$this->actions()->rotateIngressTlsKey());
    }

    public function render(): View
    {
        $data = $this->data();

        return view('livewire.node-cluster.show', [
            'nodesNeedAttention' => $this->cluster->hasNodesNeedingAttention(),
            ...match ($this->section) {
                'general' => $data->general(),
                'resources' => $data->resources($this->resourceSearch),
                'nodes' => $data->servers(),
                'firewall' => $data->firewall(),
                'advanced' => $data->advanced(),
                default => [],
            },
        ]);
    }

    private function data(): ClusterPageData
    {
        return new ClusterPageData($this->cluster, auth()->user());
    }

    private function actions(): ClusterPageActions
    {
        return new ClusterPageActions($this->cluster, auth()->user());
    }

    /** @return array<string, mixed> */
    private function formInput(): array
    {
        return $this->only(array_keys($this->data()->formValues()));
    }

    /** @param  array{0: 'success'|'error'|'info', 1: string}  $toast */
    private function saveForm(array $toast): void
    {
        $this->resetErrorBag();
        $this->fillFromCluster();
        $this->dispatch(...$toast);
    }

    private function fillFromCluster(): void
    {
        $this->fill($this->data()->formValues());
    }

    /** @param  array{toast: array{0: 'success'|'error'|'info', 1: string}, created: bool, rule: array<string, mixed>}  $result */
    private function showNewFirewallRule(array $result): void
    {
        if ($result['created']) {
            $this->dispatchFirewallRulesChanged();
        }
        $this->dispatch(...$result['toast']);
    }

    /**
     * Sends the current rules to the traffic map, which Livewire does not re-render.
     */
    private function dispatchFirewallRulesChanged(): void
    {
        $this->dispatch('firewall-rules-changed', rules: $this->data()->firewallCanvasRules());
    }
}
