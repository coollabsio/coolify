<?php

namespace App\Support;

use App\Actions\Node\Build\FetchNodeImage;
use App\Actions\Node\CreateMoveOperation;
use App\Actions\Node\NotifyNodeReachability;
use App\Actions\Node\ReadImageArchitectures;
use App\Models\Node;
use App\Models\NodeWorkload;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use RuntimeException;

/**
 * What the "Move to another server" dialog of a cluster application shows, for both UIs: Livewire
 * Project\ClusterApplication\Show and ClusterResourceLayout (Svelte). ClusterLifecycle::move() does the move.
 */
final class ClusterMoveOptions
{
    /**
     * Servers the application can move from and to. A source runs one replica of it: a server with
     * more needs a change of the replicas or the selection (decision 0042). Targets are servers of
     * the same cluster that run workloads and do not run this application yet.
     *
     * @param  string  $sourceUuid  The selected source; another value is the first source.
     * @param  string  $targetUuid  The selected target; another value is the first target.
     * @return array{moveSourceOptions: list<array{value: string, label: string}>, moveTargetOptions: list<array{value: string, label: string, description: ?string, disabled: bool}>, moveRecovery: array{source: string, error: ?string}|null, moveGroup: list<string>, moveImage: array{error: ?string}|null}
     */
    public static function for(NodeWorkload $workload, string $sourceUuid, string $targetUuid): array
    {
        $sources = self::sources($workload);
        $clusterIds = $workload->nodes->pluck('node_cluster_id')->filter()->unique()->values();
        $targets = $clusterIds->isEmpty() ? collect() : Node::query()
            ->where('team_id', $workload->team_id)
            ->whereIn('node_cluster_id', $clusterIds)
            ->whereKeyNot([...$workload->nodes->modelKeys(), ...$workload->unselectedNodeIds()])
            ->orderBy('name')
            ->get()
            ->filter(fn (Node $node): bool => $node->role->runsWorkloads() && Gate::allows('placeResource', $node));
        $architectures = $targets->isEmpty() ? null : ReadImageArchitectures::forWorkload($workload);
        $source = $sources->firstWhere('uuid', $sourceUuid) ?? $sources->first();

        return [
            'moveSourceOptions' => $sources->map(fn (Node $node): array => ['value' => $node->uuid, 'label' => $node->name])->all(),
            // A server of another CPU architecture is listed, but disabled with the reason (decision 0020).
            'moveTargetOptions' => $targets->map(fn (Node $node): array => CpuArchitecture::nodeOption($node, $architectures))->values()->all(),
            'moveRecovery' => self::recovery($workload, $source),
            // The services that share stack volumes with this one move with it (decision 0024).
            'moveGroup' => $workload->volumeGroup()->slice(1)->pluck('stack_service')->filter()->values()->all(),
            'moveImage' => self::image($workload, $source, $targets->firstWhere('uuid', $targetUuid) ?? $targets->first()),
        ];
    }

    /**
     * The servers that run exactly one replica of the application, by name.
     *
     * @return Collection<int, Node>
     */
    public static function sources(NodeWorkload $workload): Collection
    {
        return $workload->nodes->groupBy('id')
            ->filter(fn (Collection $placements): bool => $placements->count() === 1)
            ->map(fn (Collection $placements): Node => $placements->first())
            ->sortBy('name')
            ->values();
    }

    /**
     * What a move does with a local image: the target copies it from the source server (decision
     * 0030), or the reason why it cannot. Null when the image is in a registry.
     *
     * @return array{error: ?string}|null
     */
    private static function image(NodeWorkload $workload, ?Node $source, ?Node $target): ?array
    {
        $revision = $workload->revisions()->latest('id')->first();
        if ($source === null || $target === null || $revision === null || ! NodeImages::isLocalImage($revision->image)) {
            return null;
        }

        return ['error' => FetchNodeImage::moveBlockedReason($source, $target, $revision, NotifyNodeReachability::isOffline($source))];
    }

    /**
     * A move from an offline server (decision 0014): the name of the server, and the reason why
     * the move is blocked. A workload with volume data waits for its server, because Coolify never
     * restores data from a backup. Null while the source is online.
     *
     * @return array{source: string, error: ?string}|null
     */
    private static function recovery(NodeWorkload $workload, ?Node $source): ?array
    {
        if ($source === null || ! NotifyNodeReachability::isOffline($source)) {
            return null;
        }
        try {
            CreateMoveOperation::ensureRecoverable($workload->volumeGroup(), $source);
            $error = null;
        } catch (RuntimeException $exception) {
            $error = $exception->getMessage();
        }

        return ['source' => $source->name, 'error' => $error];
    }
}
