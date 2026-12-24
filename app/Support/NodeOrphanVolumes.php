<?php

namespace App\Support;

use App\Models\Node;
use App\Models\NodeVolume;
use App\Models\NodeVolumeCopy;

/**
 * The orphan volumes of the "Containers" page of a cluster server, for Livewire\Node\Show and
 * Web\Cluster\NodePages\NodeContainersPage.
 */
final class NodeOrphanVolumes
{
    /**
     * Coolify volumes on this server that no volume or retained copy of this team owns here, for
     * example after an application was deleted without its volumes. Coolify never deletes them.
     *
     * @return list<string>
     */
    public static function for(Node $node): array
    {
        $names = collect($node->volume_inventory ?? [])
            ->filter(fn ($name): bool => is_string($name) && str_starts_with($name, NodeVolume::PODMAN_PREFIX));
        if ($names->isEmpty()) {
            return [];
        }
        $uuids = $names->map(fn (string $name): string => substr($name, strlen(NodeVolume::PODMAN_PREFIX)))->values()->all();
        $known = NodeVolume::query()
            ->where('team_id', $node->team_id)
            ->whereIn('uuid', $uuids)
            ->where(fn ($query) => $query
                ->where('node_id', $node->id)
                ->orWhereHas('copies', fn ($copies) => $copies->where('node_id', $node->id)->whereNull('podman_name')))
            ->pluck('uuid')
            ->map(fn (string $uuid): string => NodeVolume::PODMAN_PREFIX.$uuid)
            // The old data of a restore on this server keeps its own name (decision 0009).
            ->merge(NodeVolumeCopy::query()
                ->where('node_id', $node->id)
                ->whereIn('podman_name', $names->all())
                ->whereHas('volume', fn ($volumes) => $volumes->where('team_id', $node->team_id))
                ->pluck('podman_name'))
            ->all();

        return $names->diff($known)->sort()->values()->all();
    }
}
