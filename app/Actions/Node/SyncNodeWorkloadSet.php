<?php

namespace App\Actions\Node;

use App\Enums\NodeWorkloadAction;
use App\Enums\NodeWorkloadDesiredState;
use App\Jobs\SyncNodeWorkloadSetJob;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeOperation;
use App\Models\NodePublishedPort;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadSetEntry;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Support\Arr;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * Sends the desired set of the workloads of a Node to Sentinel (decision 0026). Coolify keeps one
 * entry for each placement `(workload, instance)` that Sentinel converges, under the set ID of the
 * placement (decision 0042), and on the Node the generation and the hash of the desired set. A
 * change sends some entries with the new generation and the hash of the full set; Sentinel answers
 * `accepted: false` when its hash then differs, and Coolify sends the full set. An entry of a
 * placement that is no longer on the Node is removed: Sentinel removes its containers. This is
 * also the fence after a recovery move (decision 0014): the first set after a reconnect does not
 * have the moved workload.
 */
class SyncNodeWorkloadSet
{
    use AsAction;

    public const CAPABILITY = 'workload.reconcile.v1';

    /** The columns of an entry that a deploy or a lifecycle operation changes. */
    private const RESTORED_COLUMNS = ['node_workload_revision_id', 'node_operation_id', 'desired_state', 'container_slot', 'replaces_slot', 'network_revision', 'pull_policy', 'redeploy'];

    /** Longer than two sends (each a 10 s connect and a 130 s response), so the lock holds for a whole sync. */
    private const LOCK_SECONDS = 330;

    /**
     * Whether Sentinel converges this workload on this Node. The rest keeps the command path.
     * Volumes, databases, and stack services converge; DeployNodeStackJob keeps the `depends_on` order.
     * A workload with published ports converges only when every usable Node of its cluster translates
     * the local rule of the desired set (decision 0037). Else the Nodes forward the port to one
     * container (decision 0016), and only the command path switches them before the old one goes.
     */
    public static function converges(Node $node, NodeWorkload $workload): bool
    {
        return $node->supportsCapability(self::CAPABILITY) === true
            && (! $workload->publishedPorts()->exists() || $node->cluster?->convergesPublishedPorts() === true);
    }

    /**
     * Sends the changed entries of the Nodes of the cluster after a change of its published ports or
     * of their capabilities: the local published ports are part of the entries (decision 0037).
     */
    public static function queueForCluster(NodeCluster $cluster, int $delaySeconds = 0): void
    {
        $cluster->nodes()->pluck('id')->each(fn (int $id) => SyncNodeWorkloadSetJob::dispatch($id)->delay($delaySeconds)->afterCommit());
    }

    /**
     * The published ports that Sentinel translates on the Node to the active slot of the entry
     * (decision 0037): the entries with the desired state running, when the cluster converges them.
     * ReconcileNodeClusterNetwork leaves these Nodes out of the rules of the port. A port forwards to
     * one container, so only the entry of instance 1 has it (decision 0042).
     *
     * @return array<int, list<array{protocol: string, host_port: int, container_port: int, source_cidrs: list<string>}>> By workload ID.
     */
    public static function localPublishedPorts(Node $node): array
    {
        if ($node->node_cluster_id === null || $node->cluster?->convergesPublishedPorts() !== true) {
            return [];
        }
        $running = NodeWorkloadSetEntry::query()
            ->where('node_id', $node->id)
            ->where('instance', 1)
            ->where('desired_state', NodeWorkloadDesiredState::RUNNING)
            ->pluck('node_workload_id');

        return NodePublishedPort::query()
            ->where('node_cluster_id', $node->node_cluster_id)
            ->whereIn('node_workload_id', $running)
            ->orderBy('protocol')
            ->orderBy('host_port')
            ->get()
            ->groupBy('node_workload_id')
            ->map(fn (Collection $ports): array => $ports->map(fn (NodePublishedPort $port): array => $port->spec())->values()->all())
            ->all();
    }

    /**
     * @param  list<string>|null  $setIds  The set IDs of the placements that changed (NodeWorkload::setId()). Null sends the full set.
     * @param  array<string, array{payload: array<string, mixed>, network_revision: int}>  $prepared  Deploys that the caller built already, by set ID.
     * @param  bool  $confirm  Only confirm the stored generation when the hashes are equal (after a reconnect).
     * @return array{sent: bool, accepted: bool, generation: int, set_hash: string}
     */
    public function handle(Node $node, ?array $setIds = null, array $prepared = [], bool $confirm = false): array
    {
        return Cache::lock("node-workload-set:{$node->id}", self::LOCK_SECONDS)->block(60, function () use ($node, $setIds, $prepared, $confirm): array {
            $node->refresh();
            $entries = $this->currentEntries($node);
            $hash = self::setHash($entries);
            $node->forceFill(['workload_set_hash' => $hash])->saveQuietly();
            if ($node->supportsCapability(self::CAPABILITY) !== true) {
                return ['sent' => false, 'accepted' => false, 'generation' => (int) $node->workload_set_generation, 'set_hash' => $hash];
            }
            $removed = $entries['removed'];
            /** @var Collection<int, NodeWorkloadSetEntry> $kept */
            $kept = $entries['kept'];
            if ($confirm) {
                if ((int) $node->workload_set_generation === 0 && $kept->isEmpty()) {
                    return ['sent' => false, 'accepted' => true, 'generation' => 0, 'set_hash' => $hash];
                }

                return $this->send($node, (int) $node->workload_set_generation, $hash, false, [], [], []);
            }
            $full = $setIds === null;
            $changed = $full ? $kept : $kept->filter(fn (NodeWorkloadSetEntry $entry): bool => in_array($entry->setId(), $setIds, true));
            $removes = $full ? [] : $removed->all();
            $result = $this->send($node, (int) $node->workload_set_generation + 1, $hash, $full, $this->puts($changed, $prepared, $entries['ports']), $removes, []);
            if (! $result['accepted'] && ! $full) {
                // A lost change, or Sentinel lost its set: send all of it.
                $result = $this->send($node, max((int) $node->refresh()->workload_set_generation, $result['generation']) + 1, $hash, true, $this->puts($kept, $prepared, $entries['ports']), [], []);
            } elseif (! $result['accepted'] && $result['generation'] >= (int) $node->refresh()->workload_set_generation) {
                // Sentinel has a newer generation than Postgres, for example after a database restore.
                $result = $this->send($node, $result['generation'] + 1, $hash, true, $this->puts($kept, $prepared, $entries['ports']), [], []);
            }

            return $result;
        });
    }

    /** Stores the hash of the desired set from Postgres, without a message to Sentinel. */
    public function refreshHash(Node $node): string
    {
        return Cache::lock("node-workload-set:{$node->id}", self::LOCK_SECONDS)->block(60, function () use ($node): string {
            $hash = self::setHash($this->currentEntries($node));
            $node->forceFill(['workload_set_hash' => $hash])->saveQuietly();

            return $hash;
        });
    }

    /**
     * Lets Sentinel forget a placement without a change of its containers, because Coolify manages it
     * with commands again.
     */
    public static function release(Node $node, NodeWorkload $workload, int $instance = 1): void
    {
        $entry = NodeWorkloadSetEntry::query()->where('node_id', $node->id)->where('node_workload_id', $workload->id)->where('instance', $instance)->first();
        if ($entry === null) {
            return;
        }
        Cache::lock("node-workload-set:{$node->id}", self::LOCK_SECONDS)->block(60, function () use ($node, $workload, $entry, $instance): void {
            $entry->delete();
            $node->refresh();
            $entries = (new self)->currentEntries($node);
            $hash = self::setHash($entries);
            $node->forceFill(['workload_set_hash' => $hash])->saveQuietly();
            if ($node->supportsCapability(self::CAPABILITY) === true) {
                rescue(fn () => (new self)->send($node, (int) $node->workload_set_generation + 1, $hash, false, [], [], [$workload->setId($instance)]));
            }
        });
    }

    /**
     * Keeps the entry of the workload in the result of the operation before the operation changes it,
     * so restoreEntry() can put it back. Only the first run keeps it: a replay finds its own change.
     * A null `previous_set_entry` means that the workload had no entry.
     */
    public static function rememberEntry(NodeOperation $operation): void
    {
        $result = $operation->refresh()->result ?? [];
        if (array_key_exists('previous_set_entry', $result)) {
            return;
        }
        $entry = NodeWorkloadSetEntry::query()->where('node_id', $operation->node_id)->where('node_workload_id', $operation->node_workload_id)->where('instance', $operation->instance())->first();
        $operation->update(['result' => [...$result, 'previous_set_entry' => $entry === null ? null : Arr::only($entry->getAttributes(), self::RESTORED_COLUMNS)]]);
    }

    /**
     * Puts back the entry that a failed or timed-out operation changed, so Sentinel does not apply the
     * change later. An entry that a newer operation changed since stays as it is.
     */
    public static function restoreEntry(NodeOperation $operation): void
    {
        $result = $operation->result ?? [];
        $workload = $operation->workload()->withoutGlobalScopes()->first();
        if (! array_key_exists('previous_set_entry', $result) || $operation->node === null || $workload === null) {
            return;
        }
        $previous = $result['previous_set_entry'];
        $instance = $operation->instance();
        $entry = NodeWorkloadSetEntry::query()->where('node_id', $operation->node_id)->where('node_workload_id', $workload->id)->where('instance', $instance)->first();
        if ($entry !== null && $entry->node_operation_id !== $operation->id) {
            return;
        }
        rescue(function () use ($operation, $workload, $entry, $previous, $instance): void {
            if ($previous === null) {
                // Coolify managed the workload with commands before: Sentinel forgets it and keeps its containers.
                if ($entry !== null) {
                    self::release($operation->node, $workload, $instance);
                }

                return;
            }
            if ($entry === null && data_get($operation->request, 'action') !== NodeWorkloadAction::REMOVE->value) {
                return;
            }
            NodeWorkloadSetEntry::query()->updateOrCreate(['node_id' => $operation->node_id, 'node_workload_id' => $workload->id, 'instance' => $instance], $previous);
            self::run($operation->node, [$workload->setId($instance)]);
        });
    }

    /**
     * The entries of the Node. An entry of a placement that is no longer on the Node, or of a
     * workload that is removed, is deleted.
     *
     * @return array{kept: Collection<int, NodeWorkloadSetEntry>, removed: Collection<int, string>, ports: array<string, array<string, mixed>>} `removed` and `ports` by set ID.
     */
    private function currentEntries(Node $node): array
    {
        $entries = NodeWorkloadSetEntry::query()
            ->with(['workload' => fn ($query) => $query->withoutGlobalScopes(), 'revision', 'operation'])
            ->where('node_id', $node->id)
            ->get()
            ->each(fn (NodeWorkloadSetEntry $entry) => $entry->setRelation('node', $node));
        $placements = $node->workloads()->withoutGlobalScopes()->get(['node_workloads.id'])
            ->keyBy(fn (NodeWorkload $workload): string => "{$workload->id}:{$workload->pivot->instance}");
        [$kept, $gone] = $entries->partition(fn (NodeWorkloadSetEntry $entry): bool => $entry->workload !== null
            && $entry->revision !== null
            && $placements->has("{$entry->node_workload_id}:{$entry->instance}")
            && $entry->workload->desired_state !== NodeWorkloadDesiredState::REMOVED);
        foreach ($gone as $entry) {
            $entry->delete();
        }
        // Only placements that were in the set: a workload of the command path keeps its containers.
        $removed = $gone->filter(fn (NodeWorkloadSetEntry $entry): bool => $entry->workload !== null)
            ->map(fn (NodeWorkloadSetEntry $entry): string => $entry->setId())
            ->unique()
            ->values();
        $localPorts = self::localPublishedPorts($node);
        $ports = [];
        foreach ($kept as $entry) {
            $setId = $entry->setId();
            if ($entry->instance === 1 && isset($localPorts[$entry->node_workload_id])) {
                // The address of the replaced slot: the local rule stays on the old container until the new one is healthy.
                $replacesIp = $entry->replaces_slot === null ? null : $placements->get("{$entry->node_workload_id}:1")?->pivot->{$entry->replaces_slot->addressColumn()};
                $ports[$setId] = [
                    'published_ports' => $localPorts[$entry->node_workload_id],
                    ...(filled($replacesIp) ? ['replaces_container_ip' => $replacesIp] : []),
                ];
            }
            $entryHash = self::entryHash($entry, $ports[$setId] ?? []);
            if ($entry->entry_hash !== $entryHash) {
                $entry->forceFill(['entry_hash' => $entryHash])->saveQuietly();
            }
        }

        return ['kept' => $kept->values(), 'removed' => $removed, 'ports' => $ports];
    }

    /** @param  array<string, mixed>  $ports  The local published ports of the entry. Empty keeps the hash of an entry without them. */
    public static function entryHash(NodeWorkloadSetEntry $entry, array $ports = []): string
    {
        return hash('sha256', json_encode([
            $entry->setId(),
            $entry->revision->uuid,
            $entry->revision->configuration_hash,
            $entry->desired_state->value,
            (int) $entry->network_revision,
            $entry->container_slot->containerName($entry->workload, $entry->instance),
            $entry->replaces_slot?->containerName($entry->workload, $entry->instance),
            $entry->operation?->uuid,
            (bool) $entry->redeploy,
            $entry->pull_policy,
            ...($ports === [] ? [] : [$ports]),
        ], JSON_THROW_ON_ERROR));
    }

    /**
     * The hash of the full set, as Sentinel computes it: SHA-256 of the lines `<workload_id>
     * <entry_hash>\n`, sorted by workload ID. The workload ID of an entry is its set ID.
     *
     * @param  array{kept: Collection<int, NodeWorkloadSetEntry>}  $entries
     */
    public static function setHash(array $entries): string
    {
        $lines = $entries['kept']
            ->map(fn (NodeWorkloadSetEntry $entry): array => [$entry->setId(), $entry->entry_hash])
            ->sortBy(fn (array $line): string => $line[0], SORT_STRING)
            ->map(fn (array $line): string => "{$line[0]} {$line[1]}\n")
            ->implode('');

        return hash('sha256', $lines);
    }

    /**
     * @param  Collection<int, NodeWorkloadSetEntry>  $entries
     * @param  array<string, array{payload: array<string, mixed>, network_revision: int}>  $prepared  By set ID.
     * @param  array<string, array<string, mixed>>  $ports  The local published ports, by set ID.
     * @return list<array<string, mixed>>
     */
    private function puts(Collection $entries, array $prepared, array $ports): array
    {
        return $entries->map(function (NodeWorkloadSetEntry $entry) use ($prepared, $ports): array {
            $setId = $entry->setId();
            $deploy = $prepared[$setId]['payload'] ?? $this->deployPayload($entry);

            return [
                'workload_id' => $setId,
                'revision_id' => $entry->revision->uuid,
                'configuration_hash' => (string) $entry->revision->configuration_hash,
                'desired_state' => $entry->desired_state->value,
                'network_revision' => (int) $entry->network_revision,
                'deploy' => $deploy,
                'replaces' => $entry->replaces_slot?->containerName($entry->workload, $entry->instance) ?? '',
                'operation_id' => $entry->operation?->uuid ?? '',
                'entry_hash' => $entry->entry_hash,
                'redeploy' => (bool) $entry->redeploy,
                // A stop of a move or a restore gives a database time to flush its data. Else the Compose
                // `stop_grace_period`, which is part of the configuration hash of the revision.
                'stop_timeout_seconds' => data_get($entry->operation?->request, 'stop_timeout_seconds') ?? $entry->revision->stopTimeoutSeconds(),
                // Flux refuses them for a Sentinel without the capability (decision 0037).
                ...($ports[$setId] ?? []),
            ];
        })->values()->all();
    }

    /**
     * Builds the container of an entry again, for the full set. The stored plan of the entry keeps
     * the container name, so this has no side effect on the slots.
     *
     * @return array<string, mixed>
     */
    private function deployPayload(NodeWorkloadSetEntry $entry): array
    {
        $operation = new NodeOperation;
        $operation->forceFill([
            'uuid' => $entry->operation?->uuid ?? (string) Str::uuid(),
            'command_type' => 'workload.deploy.v1',
            'node_id' => $entry->node_id,
            'node_workload_id' => $entry->node_workload_id,
            'node_workload_revision_id' => $entry->node_workload_revision_id,
            'request' => [
                'pull_policy' => $entry->pull_policy,
                'instance' => $entry->instance,
                'container' => ['slot' => $entry->container_slot->value, 'replaces' => $entry->replaces_slot?->value],
            ],
        ]);
        $operation->setRelation('node', $entry->node);
        $operation->setRelation('workload', $entry->workload);
        $operation->setRelation('revision', $entry->revision);
        $operation->setRelation('requestedBy', null);

        return DispatchWorkloadDeployment::make()->prepare($operation)['payload'];
    }

    /**
     * @param  list<array<string, mixed>>  $puts
     * @param  list<string>  $removes
     * @param  list<string>  $releases
     * @return array{sent: bool, accepted: bool, generation: int, set_hash: string}
     */
    private function send(Node $node, int $generation, string $hash, bool $full, array $puts, array $removes, array $releases): array
    {
        $url = config('constants.flux.internal_url');
        $token = config('constants.flux.internal_token');
        if (! is_string($url) || $url === '' || ! is_string($token) || $token === '') {
            throw new RuntimeException('Flux internal API configuration is incomplete.');
        }
        try {
            $response = Http::withToken($token)
                ->acceptJson()
                ->connectTimeout(10)
                ->timeout(130)
                ->post(rtrim($url, '/').'/v1/commands/workload.reconcile', [
                    'server_id' => $node->uuid,
                    'command_id' => (string) Str::uuid(),
                    'generation' => $generation,
                    'set_hash' => $hash,
                    'full' => $full,
                    'puts' => $puts,
                    'removes' => $removes,
                    'releases' => $releases,
                ]);
        } catch (ConnectionException) {
            return ['sent' => false, 'accepted' => false, 'generation' => (int) $node->workload_set_generation, 'set_hash' => $hash];
        }
        if (in_array($response->status(), [404, 503, 504], true)) {
            // The Node is offline. Its Hello carries its generation and hash; a difference sends the full set.
            return ['sent' => false, 'accepted' => false, 'generation' => (int) $node->workload_set_generation, 'set_hash' => $hash];
        }
        $response->throw();
        $accepted = (bool) $response->json('accepted');
        $reported = (int) $response->json('generation');
        if ($accepted || $reported > (int) $node->workload_set_generation) {
            $node->forceFill(['workload_set_generation' => max($reported, $accepted ? $generation : 0)])->saveQuietly();
        }
        foreach ((array) $response->json('statuses', []) as $status) {
            if (is_array($status)) {
                rescue(fn () => RecordNodeWorkloadStatus::run($node, $status, fromEvent: false));
            }
        }

        return ['sent' => true, 'accepted' => $accepted, 'generation' => $reported, 'set_hash' => (string) $response->json('set_hash')];
    }
}
