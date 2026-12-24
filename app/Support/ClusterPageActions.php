<?php

namespace App\Support;

use App\Actions\Node\AssignNodeToCluster;
use App\Actions\Node\DeleteNodeCluster;
use App\Actions\Node\ManageNodeClusterNetwork;
use App\Actions\Node\ManageNodeClusterSettings;
use App\Actions\Node\RemoveNodeFromCluster;
use App\Actions\Node\SetNodeBuilder;
use App\Actions\Node\SetNodeIngress;
use App\Actions\Node\SetNodeTlsIssuer;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeFirewallRule;
use App\Models\User;
use DomainException;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use RuntimeException;

/**
 * The actions of the cluster pages, for Livewire\NodeCluster\Show and the Svelte pages (ClusterActionController).
 *
 * Each method checks the policy, refreshes the cluster that it got, and answers the toast that the page shows:
 * [type, message] in plain text. A ValidationException uses the field names of the forms (ClusterPageData::formValues()).
 *
 * @phpstan-type Toast array{0: 'success'|'error'|'info', 1: string}
 */
final class ClusterPageActions
{
    /** The field names of ManageNodeClusterSettings to the field names of the forms. */
    private const FIELDS = [
        'wireguard_interface' => 'wireguardInterface',
        'wireguard_port' => 'wireguardPort',
        'cpu_pressure_threshold' => 'cpuPressureThreshold',
        'memory_pressure_threshold' => 'memoryPressureThreshold',
        'disk_pressure_threshold' => 'diskPressureThreshold',
        'resource_stale_after_minutes' => 'resourceStaleAfterMinutes',
        'failover_delay_seconds' => 'failoverDelaySeconds',
        'is_failover_paused' => 'isFailoverPaused',
        'image_storage' => 'imageStorage',
        'image_repository' => 'imageRepository',
        'image_registry_credential_uuid' => 'imageRegistryCredentialUuid',
        'source' => 'firewallSourceUuid',
        'source_type' => 'firewallSourceUuid',
        'destination' => 'firewallDestinationUuid',
        'protocol' => 'firewallProtocol',
        'port' => 'firewallPort',
    ];

    public function __construct(private NodeCluster $cluster, private User $user) {}

    /**
     * @param  array<string, mixed>  $input
     * @return Toast
     */
    public function saveSettings(array $input): array
    {
        $this->authorizeUpdate();
        $this->withFormFields(fn () => ManageNodeClusterSettings::make()->updateSettings($this->cluster, [
            'name' => $input['name'],
            'description' => $input['description'],
            'cidr' => $input['cidr'],
            'wireguard_interface' => $input['wireguardInterface'],
            'wireguard_port' => $input['wireguardPort'],
        ], $this->user));
        $this->cluster->refresh();

        return ['success', 'Cluster settings saved.'];
    }

    /**
     * @param  array<string, mixed>  $input
     * @return Toast
     */
    public function savePressurePolicy(array $input): array
    {
        $this->authorizeUpdate();
        $this->withFormFields(fn () => ManageNodeClusterSettings::make()->updatePressurePolicy($this->cluster, [
            'cpu_pressure_threshold' => $input['cpuPressureThreshold'],
            'memory_pressure_threshold' => $input['memoryPressureThreshold'],
            'disk_pressure_threshold' => $input['diskPressureThreshold'],
            'resource_stale_after_minutes' => $input['resourceStaleAfterMinutes'],
        ], $this->user));

        return ['success', 'Deployment pressure policy saved.'];
    }

    /**
     * @param  array<string, mixed>  $input
     * @return Toast
     */
    public function saveFailover(array $input): array
    {
        $this->authorizeUpdate();
        $this->withFormFields(fn () => ManageNodeClusterSettings::make()->updateFailover($this->cluster, [
            'failover_delay_seconds' => $input['failoverDelaySeconds'],
            'is_failover_paused' => $input['isFailoverPaused'],
        ], $this->user));

        return ['success', 'Failover settings saved.'];
    }

    /**
     * Saves where the builds of this cluster are stored. Images in the previous storage are not copied.
     *
     * @param  array<string, mixed>  $input
     * @return Toast
     */
    public function saveImageStorage(array $input): array
    {
        $this->authorizeUpdate();
        $changed = $this->withFormFields(fn (): bool => ManageNodeClusterSettings::make()->updateImageStorage(
            $this->cluster, $input['imageStorage'], $input['imageRepository'], $input['imageRegistryCredentialUuid'], $this->user,
        ));
        $this->cluster->refresh();

        return ['success', $changed
            ? 'Image storage saved. Deploy each Git application again, so that its image is in the new storage.'
            : 'Image storage saved.'];
    }

    /** @return Toast */
    public function assignNode(?string $nodeUuid): array
    {
        abort_unless(nodesEnabled(), 404);
        $this->authorizeUpdate();
        Validator::make(['nodeUuid' => $nodeUuid], ['nodeUuid' => ['required', 'string']], [], ['nodeUuid' => 'server'])->validate();
        $node = Node::query()->where('team_id', $this->cluster->team_id)->whereNull('node_cluster_id')->where('uuid', $nodeUuid)->firstOrFail();

        return $this->run(fn () => AssignNodeToCluster::run($this->cluster, $node, $this->user), 'Server assigned to the cluster.');
    }

    /** @return Toast */
    public function removeNode(string $nodeUuid): array
    {
        $this->authorizeUpdate();
        $node = $this->node($nodeUuid);

        return $this->run(fn () => RemoveNodeFromCluster::run($this->cluster, $node, $this->user), 'Server removed from the cluster.');
    }

    /** @return Toast */
    public function setIngress(string $nodeUuid, bool $enabled): array
    {
        $this->authorizeUpdate();
        $node = $this->node($nodeUuid);

        return $this->run(
            fn () => SetNodeIngress::run($this->cluster, $node, $enabled, $this->user),
            $enabled ? "Ingress turned on for {$node->name}." : "Ingress turned off for {$node->name}.",
        );
    }

    /** @return Toast */
    public function makeTlsIssuer(string $nodeUuid): array
    {
        $this->authorizeUpdate();
        $node = $this->node($nodeUuid);

        return $this->run(fn () => SetNodeTlsIssuer::run($this->cluster, $node, $this->user), "{$node->name} is now the certificate issuer.");
    }

    /** @return Toast */
    public function setBuilder(string $nodeUuid, bool $enabled): array
    {
        $this->authorizeUpdate();
        $node = $this->node($nodeUuid);

        return $this->run(
            fn () => SetNodeBuilder::run($this->cluster, $node, $enabled, $this->user),
            $enabled ? "Builds turned on for {$node->name}." : "Builds turned off for {$node->name}.",
        );
    }

    /**
     * The "Add application rule" form. Its source is `node:<uuid>` or `workload:<uuid>`.
     *
     * @param  array<string, mixed>  $input
     * @return array{toast: Toast, created: bool, rule: array{uuid: string, sourceType: string, sourceUuid: string, destinationUuid: string, protocol: string, port: int}}
     */
    public function addFirewallRule(array $input): array
    {
        abort_unless(nodesEnabled(), 404);
        $this->authorizeUpdate();
        $isIcmp = $input['firewallProtocol'] === 'icmp';
        $validated = Validator::make($isIcmp ? [...$input, 'firewallPort' => 0] : $input, [
            'firewallSourceUuid' => ['required', 'string'],
            'firewallDestinationUuid' => ['required', 'string'],
            'firewallProtocol' => ['required', Rule::in(['tcp', 'udp', 'icmp'])],
            'firewallPort' => $isIcmp ? ['required', 'integer', 'in:0'] : ['required', 'integer', 'between:1,65535'],
        ])->validate();
        [$sourceType, $sourceUuid] = array_pad(explode(':', $validated['firewallSourceUuid'], 2), 2, '');

        return $this->createFirewallRule($sourceType, $sourceUuid, $validated['firewallDestinationUuid'], $validated['firewallProtocol'], (int) $validated['firewallPort']);
    }

    /**
     * @return array{toast: Toast, created: bool, rule: array{uuid: string, sourceType: string, sourceUuid: string, destinationUuid: string, protocol: string, port: int}}
     */
    public function createFirewallRule(string $sourceType, string $sourceUuid, string $destinationUuid, string $protocol, int $port): array
    {
        $this->authorizeUpdate();
        $result = $this->withFormFields(fn (): array => ManageNodeClusterSettings::make()->addFirewallRule($this->cluster, $sourceType, $sourceUuid, $destinationUuid, $protocol, $port, $this->user));

        return [
            'toast' => ['success', $result['created'] ? 'Firewall rule added and reconciliation queued.' : 'The firewall rule already exists.'],
            'created' => $result['created'],
            'rule' => [
                'uuid' => $result['rule']->uuid,
                'sourceType' => $sourceType,
                'sourceUuid' => $sourceUuid,
                'destinationUuid' => $destinationUuid,
                'protocol' => $result['rule']->protocol,
                'port' => $result['rule']->port,
            ],
        ];
    }

    /** @return Toast */
    public function removeFirewallRule(string $ruleUuid): array
    {
        $this->authorizeUpdate();
        $rule = NodeFirewallRule::query()->where('node_cluster_id', $this->cluster->id)->where('uuid', $ruleUuid)->firstOrFail();
        ManageNodeClusterSettings::make()->removeFirewallRule($this->cluster, $rule, $this->user);

        return ['success', 'Firewall rule removed and reconciliation queued.'];
    }

    /** @return Toast */
    public function reconcileNetwork(): array
    {
        $this->authorizeUpdate();
        try {
            $queued = ManageNodeClusterNetwork::make()->reconcile($this->cluster, $this->user);
        } catch (RuntimeException $exception) {
            return ['error', $exception->getMessage()];
        }
        $this->cluster->refresh();

        return $queued
            ? ['success', 'Cluster network reconciliation queued.']
            : ['info', 'Cluster network reconciliation is already running.'];
    }

    /** @return Toast */
    public function repairNetwork(): array
    {
        $this->authorizeUpdate();
        try {
            ManageNodeClusterNetwork::make()->repair($this->cluster, $this->user);
        } catch (LockTimeoutException|RuntimeException $exception) {
            return ['error', $exception->getMessage()];
        }
        $this->cluster->refresh();

        return ['success', 'Cluster network state restored over SSH. Reconcile the network to verify current state.'];
    }

    /**
     * Upgrades Sentinel on the cluster's servers one at a time, stopping at the first failure. Success: the upgrade is queued.
     *
     * @return Toast
     */
    public function upgradeSentinel(): array
    {
        $this->authorizeUpdate();
        try {
            $nodes = ManageNodeClusterNetwork::make()->upgradeSentinel($this->cluster, $this->user);
        } catch (RuntimeException $exception) {
            return ['error', $exception->getMessage()];
        }

        return $nodes->isEmpty()
            ? ['info', 'Sentinel is up to date on every server of this cluster.']
            : ['success', 'Sentinel upgrade queued. Servers are upgraded one at a time.'];
    }

    /** @return Toast */
    public function rotateIngressTlsKey(): array
    {
        $this->authorizeUpdate();
        try {
            $this->cluster->rotateIngressTlsKey($this->user);
        } catch (RuntimeException $exception) {
            return ['error', $exception->getMessage()];
        }

        return ['success', 'HTTPS key rotation started. The issuer seals the certificates again and orders new ones.'];
    }

    /**
     * Deletes the cluster. The caller confirms the password first.
     *
     * @return string|null Why the cluster cannot be deleted, or null when it is deleted.
     */
    public function delete(): ?string
    {
        try {
            DeleteNodeCluster::run($this->cluster, $this->user);
        } catch (DomainException $exception) {
            return $exception->getMessage();
        }

        return null;
    }

    private function authorizeUpdate(): void
    {
        Gate::forUser($this->user)->authorize('update', $this->cluster);
    }

    private function node(string $uuid): Node
    {
        return Node::query()->where('team_id', $this->cluster->team_id)->where('node_cluster_id', $this->cluster->id)->where('uuid', $uuid)->firstOrFail();
    }

    /** @return Toast */
    private function run(callable $action, string $success): array
    {
        try {
            $action();
        } catch (DomainException $exception) {
            return ['error', $exception->getMessage()];
        }
        $this->cluster->refresh();

        return ['success', $success];
    }

    /**
     * Shows the errors of ManageNodeClusterSettings on the fields of the forms, one message for each field.
     *
     * @template T
     *
     * @param  callable(): T  $action
     * @return T
     */
    private function withFormFields(callable $action): mixed
    {
        try {
            return $action();
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages(
                collect($exception->errors())
                    ->mapWithKeys(fn (array $messages, string $field): array => [self::FIELDS[$field] ?? $field => $messages[0]])
                    ->all(),
            );
        }
    }
}
