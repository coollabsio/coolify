<?php

namespace App\Support;

use App\Actions\Node\MoveV4ResourceToCluster;
use App\Enums\DomainDnsStatus;
use App\Enums\NodeRole;
use App\Models\Application;
use App\Models\ClusterMove;
use App\Models\Environment;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\Service;
use App\Models\User;
use App\Services\ClusterMove\ClusterMoveForward;
use App\Services\ClusterMove\ClusterMoveMapper;
use App\Services\Dns\DomainDnsStatusDetector;
use App\Services\Dns\NodeWorkloadDnsRecords;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use RuntimeException;

/**
 * The Move to cluster section of a v4 application, database, or service (decision 0041) for both UIs: Livewire
 * Project\Shared\MoveToCluster and Sections\MoveToClusterController (Svelte). The caller authorizes `update` on the
 * resource before it shows the form. Every submitted ID is looked up in the team of the resource, and
 * MoveV4ResourceToCluster authorizes the check, the move, and Move back.
 */
final class MoveToClusterForm
{
    /** @var Collection<int, NodeCluster>|null */
    private ?Collection $clusters = null;

    public function __construct(private Model $resource, private User $user) {}

    /** Whether the section shows for this resource (to a user who can update it). */
    public static function isAvailable(Model $resource): bool
    {
        return nodesEnabled() && ClusterMoveMapper::supports($resource);
    }

    /**
     * Runs the checks of the move. Nothing changes.
     *
     * @return array{reasons: list<string>, lostSettings: list<string>}
     */
    public function check(mixed $clusterId, mixed $environmentId, mixed $nodeId): array
    {
        try {
            [$cluster, $environment, $node] = $this->selection($clusterId, $environmentId, $nodeId);

            return [
                'reasons' => MoveV4ResourceToCluster::check($this->resource, $cluster, $environment, $node, $this->user),
                'lostSettings' => ClusterMoveMapper::lostSettings($this->resource),
            ];
        } catch (AuthorizationException $exception) {
            return ['reasons' => [$exception->getMessage()], 'lostSettings' => []];
        } catch (ValidationException $exception) {
            return ['reasons' => self::reasons($exception), 'lostSettings' => []];
        }
    }

    /** @throws ValidationException With the reasons why the resource cannot move. */
    public function move(mixed $clusterId, mixed $environmentId, mixed $nodeId): void
    {
        [$cluster, $environment, $node] = $this->selection($clusterId, $environmentId, $nodeId);
        MoveV4ResourceToCluster::run($this->resource, $cluster, $environment, $node, $this->user);
    }

    public function moveBack(): void
    {
        $move = $this->latestMove() ?? throw new RuntimeException('This resource has no move.');
        MoveV4ResourceToCluster::moveBack($move, $this->user);
    }

    /** Ends the forward from the v4 proxy before DNS or the 24-hour minimum ends it. */
    public function stopForwarding(): void
    {
        Gate::forUser($this->user)->authorize('update', $this->resource);
        $move = $this->latestMove();
        if ($move === null || ! $move->hasActiveForward()) {
            throw new RuntimeException('The v4 proxy does not forward the domains of this resource.');
        }
        ClusterMoveForward::end($move, 'stopped by '.$this->user->name.'.');
    }

    /** @return list<string> */
    public static function reasons(ValidationException $exception): array
    {
        return collect($exception->errors())->flatten()->values()->all();
    }

    public function latestMove(): ?ClusterMove
    {
        return ClusterMove::latestOf($this->resource);
    }

    /** @return Collection<int, NodeCluster> */
    public function clusters(): Collection
    {
        return $this->clusters ??= NodeCluster::query()->where('team_id', $this->teamId())->orderBy('name')->get();
    }

    /** @return list<array{value: string, label: string}> */
    public function clusterOptions(): array
    {
        return $this->clusters()->map(fn (NodeCluster $item): array => ['value' => (string) $item->id, 'label' => $item->name])->values()->all();
    }

    /** @return list<array{value: string, label: string}> */
    public function environmentOptions(): array
    {
        return Environment::query()
            ->with('project')
            ->whereHas('project', fn ($query) => $query->where('team_id', $this->teamId()))
            ->get()
            ->sortBy(fn (Environment $environment): string => $environment->project->name.'/'.$environment->name)
            ->map(fn (Environment $environment): array => ['value' => (string) $environment->id, 'label' => $environment->project->name.' / '.$environment->name])
            ->values()->all();
    }

    /** @return list<array{value: string, label: string}> */
    public function nodeOptions(?NodeCluster $cluster): array
    {
        return [
            ['value' => '', 'label' => 'Automatic placement'],
            ...($cluster?->nodes()->whereIn('role', [NodeRole::WORKER, NodeRole::CONTROLLER_WORKER])->orderBy('name')->get()
                ->map(fn (Node $node): array => ['value' => (string) $node->id, 'label' => $node->name])->values()->all() ?? []),
        ];
    }

    /**
     * After a completed move: the domains of the cluster resource, each with the ingress addresses that its DNS misses.
     *
     * @return array{hostnames: list<array<string, mixed>>}|null
     */
    public function completedDns(?ClusterMove $move): ?array
    {
        if ($move?->status !== ClusterMove::COMPLETED) {
            return null;
        }
        $workloads = $move->stack?->workloads()->get() ?? collect([$move->workload])->filter();
        $hostnames = $workloads->filter(fn (NodeWorkload $workload): bool => filled($workload->domains))
            ->flatMap(fn (NodeWorkload $workload): array => app(NodeWorkloadDnsRecords::class)->status($workload)['hostnames'] ?? []);

        return $hostnames->isEmpty() ? null : ['hostnames' => $hostnames->values()->all()];
    }

    /**
     * After the checks passed: the DNS status of each domain that moves, and the records to create, with the ingress
     * addresses of the selected cluster. Zones and tokens come from the team of the resource.
     *
     * @return array{domainDns: list<array{hostname: string, status: DomainDnsStatus, provider: ?string}>, manualDnsDomains: list<string>, ingressAddresses: list<string>}
     */
    public function domainDns(?NodeCluster $cluster): array
    {
        $detector = app(DomainDnsStatusDetector::class);
        $domainDns = $cluster === null ? [] : collect($this->v4Hostnames())
            ->map(fn (string $hostname): array => ['hostname' => $hostname, ...$detector->detect($this->teamId(), $hostname)])
            ->all();

        return [
            'domainDns' => $domainDns,
            // Domains whose DNS record Coolify does not change at the move: the user must change them.
            'manualDnsDomains' => collect($domainDns)->reject(fn (array $domain): bool => $domain['status'] === DomainDnsStatus::Automatic)->pluck('hostname')->values()->all(),
            'ingressAddresses' => $domainDns === [] ? [] : app(NodeWorkloadDnsRecords::class)->clusterIngressAddresses($cluster, $this->teamId()),
        ];
    }

    /**
     * The cluster, environment, and server of the form, each of the team of the resource.
     *
     * @return array{0: NodeCluster, 1: Environment, 2: ?Node}
     */
    private function selection(mixed $clusterId, mixed $environmentId, mixed $nodeId): array
    {
        $cluster = $this->clusters()->firstWhere('id', (int) $clusterId)
            ?? throw ValidationException::withMessages(['move' => ['Select a cluster of the team.']]);
        $environment = Environment::query()
            ->whereKey((int) $environmentId)
            ->whereHas('project', fn ($query) => $query->where('team_id', $this->teamId()))
            ->first() ?? throw ValidationException::withMessages(['move' => ['Select an environment of the team.']]);
        $node = filled($nodeId)
            ? ($cluster->nodes()->whereKey((int) $nodeId)->first() ?? throw ValidationException::withMessages(['move' => ['Select a server of the cluster.']]))
            : null;

        return [$cluster, $environment, $node];
    }

    private function teamId(): int
    {
        return (int) $this->resource->team()?->id;
    }

    /**
     * The domains of the v4 resource that move to the cluster, without the generated sslip.io domains of the v4 server.
     *
     * @return list<string>
     */
    private function v4Hostnames(): array
    {
        $resource = $this->resource;
        $urls = match (true) {
            $resource instanceof Service => $resource->applications()->pluck('fqdn')->all(),
            $resource instanceof Application && $resource->build_pack === 'dockercompose' => collect(json_decode((string) $resource->docker_compose_domains, true) ?: [])
                ->map(fn ($entry): string => (string) data_get($entry, 'domain'))->all(),
            $resource instanceof Application => [(string) $resource->fqdn],
            default => [],
        };
        $server = $resource->destination?->server;

        return collect(ClusterMoveMapper::urlRoutes(implode(',', array_filter($urls)), $server, 80))
            ->pluck('host')
            ->reject(fn (string $host): bool => str_ends_with($host, '.sslip.io'))
            ->unique()
            ->values()
            ->all();
    }
}
