<?php

namespace App\Support;

use App\Actions\Node\ManageNodeDatabaseBackups;
use App\Actions\Node\ScaleNodeWorkload;
use App\Actions\Node\UpdateNodeWorkloadDomains;
use App\Enums\NodeVolumeCopyState;
use App\Models\NodeContainer;
use App\Models\NodeStack;
use App\Models\NodeStackDeployment;
use App\Models\NodeVolume;
use App\Models\NodeVolumeMount;
use App\Models\NodeWorkload;
use App\Models\ScheduledVolumeBackup;
use Illuminate\Database\Eloquent\Collection;

/**
 * What the pages of a cluster stack show, for both UIs: Livewire Project\ClusterStack\Show and the
 * Web\Resource\Sections\ClusterStack*Section classes (Svelte). ClusterStackSettings has the actions.
 */
final class ClusterStackData
{
    /** @return Collection<int, NodeWorkload> */
    public static function workloads(NodeStack $stack): Collection
    {
        return NodeWorkload::query()
            ->where('node_stack_id', $stack->id)
            ->with(['nodes', 'revisions' => fn ($query) => $query->latest('id')->limit(1)])
            ->orderBy('id')
            ->get();
    }

    /**
     * One row for each service, like the v4 Compose resources table.
     *
     * @param  Collection<int, NodeWorkload>  $workloads
     * @return list<array<string, mixed>>
     */
    public static function services(NodeStack $stack, Collection $workloads): array
    {
        $containers = NodeContainer::query()
            ->whereIn('node_workload_id', $workloads->pluck('id'))
            ->where('is_managed', true)
            ->get()
            ->groupBy('node_workload_id');
        $dependencies = $stack->dependencies();

        return $workloads->map(function (NodeWorkload $workload) use ($stack, $containers, $dependencies): array {
            $container = $containers->get($workload->id)?->sortByDesc(fn (NodeContainer $container): int => $container->state === 'running' ? 1 : 0)->first();
            $statusType = match (true) {
                $container === null => 'neutral',
                $container->health_status === 'unhealthy' || ($workload->isRunning() && $container->isRestarting()) => 'error',
                $container->state === 'running' => $container->health_status === 'starting' ? 'warning' : 'success',
                $container->exit_code === 0 && $workload->isRunning() => 'success',
                default => 'error',
            };
            $placements = ScaleNodeWorkload::labelledPlacements($workload->nodes);
            $serviceParameters = [
                'project_uuid' => $stack->project->uuid,
                'environment_uuid' => $stack->environment->uuid,
                'workload_uuid' => $workload->uuid,
            ];

            return [
                'uuid' => $workload->uuid,
                'service' => $workload->stack_service,
                'title' => str($workload->stack_service)->headline()->value(),
                'isDatabase' => $workload->isDatabase(),
                'image' => $workload->revisions->first()?->image,
                'build' => $workload->buildsFromGit()
                    ? '/'.ltrim(trim((string) $workload->base_directory, '/').'/'.($workload->dockerfile_location ?: 'Dockerfile'), '/').(filled($workload->build_target) ? " (target {$workload->build_target})" : '')
                    : null,
                'server' => $workload->nodes->first()?->name,
                'placements' => $placements,
                'placementLabels' => implode(', ', array_column($placements, 'label')),
                'mountsContainerSocket' => $workload->mountsContainerSocket(),
                'running' => $container?->state === 'running',
                'status' => $container === null ? 'not deployed' : trim(($workload->isRunning() && $container->isRestarting() ? 'restarting' : $container->state).' '.($container->health_status && $container->health_status !== 'unknown' ? "({$container->health_status})" : '')),
                'statusType' => $statusType,
                'domains' => array_map(UpdateNodeWorkloadDomains::url(...), $workload->domain_routes ?? []),
                'waitsFor' => collect($dependencies[$workload->stack_service] ?? [])
                    ->map(fn (string $condition, string $dependency): string => $dependency.' ('.str($condition)->after('service_')->replace('_', ' ').')')
                    ->implode(', '),
                'href' => route('project.cluster-application.show', $serviceParameters, absolute: false),
                'domainsHref' => route('project.cluster-application.domains', $serviceParameters, absolute: false),
                'storageHref' => route('project.cluster-application.storage', $serviceParameters, absolute: false),
                'backupsHref' => route('project.cluster-application.backups', $serviceParameters, absolute: false),
            ];
        })->all();
    }

    /**
     * The volume mounts of a service: its own volumes, and the shared volumes of the stack (decision 0024).
     *
     * @return list<array{name: string, path: string, readOnly: bool, shared: bool}>
     */
    public static function mounts(NodeWorkload $workload): array
    {
        $own = $workload->volumes()->whereNull('detached_at')->get()
            ->map(fn (NodeVolume $volume): array => ['name' => $volume->name, 'path' => (string) $volume->mount_path, 'readOnly' => false, 'shared' => false]);
        $shared = $workload->stackVolumes()->get()
            ->map(fn (NodeVolume $volume): array => ['name' => $volume->name, 'path' => (string) $volume->pivot->mount_path, 'readOnly' => (bool) $volume->pivot->read_only, 'shared' => true]);

        return $own->concat($shared)->sortBy('path')->values()->all();
    }

    /** The number of volume backup schedules of a service, with the dump schedules of a database. */
    public static function backupSchedules(NodeWorkload $workload): int
    {
        $volumes = $workload->volumes()->whereNull('detached_at')->pluck('id')->merge($workload->stackVolumes()->pluck('node_volumes.id'));
        $count = ScheduledVolumeBackup::query()->where('backupable_type', (new NodeVolume)->getMorphClass())->whereIn('backupable_id', $volumes)->count();

        return $count + ($workload->isDatabase() ? ManageNodeDatabaseBackups::schedulesOf($workload)->count() : 0);
    }

    /**
     * What the last change of the Compose file did.
     *
     * @return ?array{commit_sha: string, parts: list<array{label: string, services: list<string>}>, kept_volumes: list<string>}
     */
    public static function composeChanges(NodeStack $stack): ?array
    {
        $changes = $stack->compose_changes;

        return $changes === null ? null : [
            'commit_sha' => (string) ($changes['commit_sha'] ?? ''),
            'parts' => array_values(array_filter([
                ['label' => 'added', 'services' => $changes['added'] ?? []],
                ['label' => 'changed', 'services' => $changes['changed'] ?? []],
                ['label' => 'removed', 'services' => $changes['removed'] ?? []],
            ], fn (array $part): bool => $part['services'] !== [])),
            'kept_volumes' => $changes['kept_volumes'] ?? [],
        ];
    }

    /** @return list<array<string, mixed>> The volumes that several services share (decision 0024). */
    public static function volumes(NodeStack $stack): array
    {
        return $stack->volumes()
            ->with(['node', 'copies', 'mounts.workload' => fn ($workloads) => $workloads->withoutGlobalScopes()])
            ->get()
            ->map(fn (NodeVolume $volume): array => [
                'uuid' => $volume->uuid,
                'name' => $volume->name,
                'server' => $volume->node?->name,
                'status' => $volume->inventoryStatus($volume->node?->freshVolumeInventory()),
                'receiving' => $volume->copies->contains('state', NodeVolumeCopyState::RECEIVING),
                'mounts' => $volume->mounts->sortBy('node_workload_id')->map(fn (NodeVolumeMount $mount): array => [
                    'service' => $mount->workload?->stack_service,
                    'path' => $mount->mount_path,
                    'readOnly' => $mount->read_only,
                ])->values()->all(),
            ])->all();
    }

    /** @return list<array<string, mixed>> The last deploys of the stack. */
    public static function deployments(NodeStack $stack): array
    {
        return $stack->deployments()->with('requestedBy:id,name')->limit(20)->get()->map(fn (NodeStackDeployment $deployment): array => [
            'uuid' => $deployment->uuid,
            'status' => $deployment->status,
            'statusType' => match ($deployment->status) {
                NodeStackDeployment::DEPLOYED => 'success',
                NodeStackDeployment::FAILED => 'error',
                default => 'warning',
            },
            'commit' => filled($deployment->commit_sha) ? substr($deployment->commit_sha, 0, 7) : null,
            'by' => $deployment->requestedBy?->name ?? ($deployment->requested_by_id === null ? 'Automatic' : null),
            'createdAt' => $deployment->created_at,
            'duration' => $deployment->finished_at ? calculateDuration($deployment->created_at, $deployment->finished_at) : null,
            'error' => $deployment->error,
        ])->all();
    }
}
