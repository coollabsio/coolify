<?php

namespace App\Livewire\Project\Shared;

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
use App\Services\ClusterMove\ClusterMoveForward;
use App\Services\ClusterMove\ClusterMoveMapper;
use App\Services\Dns\DomainDnsStatusDetector;
use App\Services\Dns\NodeWorkloadDnsRecords;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use RuntimeException;
use Throwable;

/**
 * The Move to cluster section of a v4 application or database (decision 0041): select the cluster,
 * the environment, and a server or automatic placement, check, and move. Shows the steps of a
 * running move, and Move back while the v4 resource is kept.
 */
class MoveToCluster extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public Model $resource;

    public ?string $clusterId = null;

    public ?string $environmentId = null;

    public ?string $nodeId = null;

    /** @var list<string>|null Null until the user runs the check. */
    public ?array $reasons = null;

    /** @var list<string> */
    public array $lostSettings = [];

    public function mount(Model $resource): void
    {
        if (! ClusterMoveMapper::supports($resource)) {
            abort(404);
        }
        $this->authorize('update', $resource);
        $this->resource = $resource;
        $this->environmentId = (string) $resource->environment_id;
        $firstCluster = $this->clusters()->first();
        $this->clusterId = $firstCluster === null ? null : (string) $firstCluster->id;
    }

    public function updated(string $property): void
    {
        if (in_array($property, ['clusterId', 'environmentId', 'nodeId'], true)) {
            if ($property === 'clusterId') {
                $this->nodeId = null;
            }
            $this->reasons = null;
        }
    }

    /** Runs the checks of the move. Nothing changes. */
    public function check(): void
    {
        try {
            [$cluster, $environment, $node] = $this->selection();
            $this->reasons = MoveV4ResourceToCluster::check($this->resource, $cluster, $environment, $node, auth()->user());
            $this->lostSettings = ClusterMoveMapper::lostSettings($this->resource);
        } catch (AuthorizationException $exception) {
            $this->reasons = [$exception->getMessage()];
        } catch (ValidationException $exception) {
            $this->reasons = collect($exception->errors())->flatten()->values()->all();
        }
    }

    public function move(): void
    {
        try {
            [$cluster, $environment, $node] = $this->selection();
            MoveV4ResourceToCluster::run($this->resource, $cluster, $environment, $node, auth()->user());
            $this->reasons = null;
            $this->dispatch('success', 'The move started.');
        } catch (ValidationException $exception) {
            $this->reasons = collect($exception->errors())->flatten()->values()->all();
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function moveBack(): void
    {
        try {
            $move = $this->latestMove() ?? throw new RuntimeException('This resource has no move.');
            MoveV4ResourceToCluster::moveBack($move, auth()->user());
            $this->dispatch('success', 'The v4 resource starts again.');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    /** Ends the forward from the v4 proxy before DNS or the 24-hour minimum ends it. */
    public function stopForwarding(): void
    {
        try {
            $this->authorize('update', $this->resource);
            $move = $this->latestMove();
            if ($move === null || ! $move->hasActiveForward()) {
                throw new RuntimeException('The v4 proxy does not forward the domains of this resource.');
            }
            ClusterMoveForward::end($move, 'stopped by '.auth()->user()->name.'.');
            $this->dispatch('success', 'The v4 proxy no longer forwards the domains.');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    /**
     * The cluster, environment, and server of the form, each of the team of the resource.
     *
     * @return array{0: NodeCluster, 1: Environment, 2: ?Node}
     */
    private function selection(): array
    {
        $cluster = $this->clusters()->firstWhere('id', (int) $this->clusterId)
            ?? throw ValidationException::withMessages(['move' => ['Select a cluster of the team.']]);
        $environment = Environment::query()
            ->whereKey((int) $this->environmentId)
            ->whereHas('project', fn ($query) => $query->where('team_id', $this->teamId()))
            ->first() ?? throw ValidationException::withMessages(['move' => ['Select an environment of the team.']]);
        $node = filled($this->nodeId)
            ? ($cluster->nodes()->whereKey((int) $this->nodeId)->first() ?? throw ValidationException::withMessages(['move' => ['Select a server of the cluster.']]))
            : null;

        return [$cluster, $environment, $node];
    }

    private function teamId(): int
    {
        return (int) $this->resource->team()?->id;
    }

    /** @return Collection<int, NodeCluster> */
    private function clusters(): Collection
    {
        return NodeCluster::query()->where('team_id', $this->teamId())->orderBy('name')->get();
    }

    /**
     * The DNS status of each domain that moves, and the records to create, with the ingress addresses of the
     * selected cluster. Zones and tokens come from the team of the resource.
     *
     * @return list<array{hostname: string, status: DomainDnsStatus, provider: ?string}>
     */
    private function domainDnsStatuses(): array
    {
        $detector = app(DomainDnsStatusDetector::class);

        return collect($this->v4Hostnames())
            ->map(fn (string $hostname): array => ['hostname' => $hostname, ...$detector->detect($this->teamId(), $hostname)])
            ->all();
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

    private function latestMove(): ?ClusterMove
    {
        return ClusterMove::latestOf($this->resource);
    }

    public function render()
    {
        $move = $this->latestMove();
        $cluster = $this->clusters()->firstWhere('id', (int) $this->clusterId);
        $environments = Environment::query()
            ->with('project')
            ->whereHas('project', fn ($query) => $query->where('team_id', $this->teamId()))
            ->get()
            ->sortBy(fn (Environment $environment): string => $environment->project->name.'/'.$environment->name);
        $dns = null;
        if ($move?->status === ClusterMove::COMPLETED) {
            $workloads = $move->stack?->workloads()->get() ?? collect([$move->workload])->filter();
            $hostnames = $workloads->filter(fn (NodeWorkload $workload): bool => filled($workload->domains))
                ->flatMap(fn (NodeWorkload $workload): array => app(NodeWorkloadDnsRecords::class)->status($workload)['hostnames'] ?? []);
            $dns = $hostnames->isEmpty() ? null : ['hostnames' => $hostnames->values()->all()];
        }

        $domainDns = $this->reasons === [] && $cluster !== null ? $this->domainDnsStatuses() : [];
        $ingressAddresses = $domainDns === [] ? [] : app(NodeWorkloadDnsRecords::class)->clusterIngressAddresses($cluster, $this->teamId());

        return view('livewire.project.shared.move-to-cluster', [
            'move' => $move,
            'clusterOptions' => $this->clusters()->map(fn (NodeCluster $item): array => ['value' => (string) $item->id, 'label' => $item->name])->values()->all(),
            'environmentOptions' => $environments->map(fn (Environment $environment): array => ['value' => (string) $environment->id, 'label' => $environment->project->name.' / '.$environment->name])->values()->all(),
            'nodeOptions' => [
                ['value' => '', 'label' => 'Automatic placement'],
                ...($cluster?->nodes()->whereIn('role', [NodeRole::WORKER, NodeRole::CONTROLLER_WORKER])->orderBy('name')->get()
                    ->map(fn (Node $node): array => ['value' => (string) $node->id, 'label' => $node->name])->values()->all() ?? []),
            ],
            'dns' => $dns,
            'domainDns' => $domainDns,
            // Domains whose DNS record Coolify does not change at the move: the user must change them.
            'manualDnsDomains' => collect($domainDns)->reject(fn (array $domain): bool => $domain['status'] === DomainDnsStatus::Automatic)->pluck('hostname')->values()->all(),
            'ingressAddresses' => $ingressAddresses,
        ]);
    }
}
