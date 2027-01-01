<?php

namespace App\Support;

use App\Actions\Node\CleanupNodeImages;
use App\Actions\Node\SetNodeBuildLimits;
use App\Models\Node;

/**
 * The data of the "General" page of a cluster server, for Livewire\Node\Show and Web\Cluster\NodePages\NodeGeneralPage.
 */
final class NodeGeneralData
{
    /**
     * The host information that Sentinel reports, by label.
     *
     * @return array<string, string>
     */
    public static function overview(Node $node): array
    {
        $metadata = $node->metadata ?? [];
        $runtime = data_get($metadata, 'container_runtime');
        $runtimeVersion = data_get($metadata, 'container_runtime_version');

        return array_map(fn (mixed $value): string => (string) $value, [
            'Hostname' => data_get($metadata, 'hostname', 'Unknown'),
            'Operating system' => data_get($metadata, 'os', 'Unknown'),
            'Architecture' => data_get($metadata, 'arch', 'Unknown'),
            'Kernel' => data_get($metadata, 'kernel', 'Unknown'),
            'CPU cores' => data_get($metadata, 'cpus', 'Unknown'),
            'Memory' => isset($metadata['memory_bytes']) ? round($metadata['memory_bytes'] / 1073741824, 1).' GB' : 'Unknown',
            'Container runtime' => $runtime ? ucfirst($runtime).($runtimeVersion ? ' '.$runtimeVersion : '') : 'Unknown',
            'Sentinel version' => data_get($metadata, 'sentinel_version', 'Unknown'),
            'Up since' => data_get($metadata, 'uptime_since', 'Unknown'),
        ]);
    }

    /**
     * The values of the forms: the properties of Livewire\Node\Show.
     *
     * @return array{connection: array<string, mixed>, imageCleanup: array{frequency: string, threshold: int}, buildLimits: array{concurrent_builds: int, memory_limit_gb: ?float, cpu_limit: ?float, cache_gb: ?int}, gpuEnabled: bool}
     */
    public static function formValues(Node $node): array
    {
        return [
            'connection' => [
                ...$node->only(['name', 'description', 'ip', 'user', 'port']),
                'settings' => array_replace([
                    'connection_timeout' => 10,
                    'server_timezone' => 'UTC',
                    'wildcard_domain' => null,
                ], $node->settings ?? []),
            ],
            'imageCleanup' => [
                'frequency' => (string) $node->image_cleanup_frequency,
                'threshold' => (int) $node->image_cleanup_threshold,
            ],
            'buildLimits' => SetNodeBuildLimits::values($node),
            'gpuEnabled' => (bool) $node->is_gpu_enabled,
        ];
    }

    /** The result of the last image cleanup, or null when none ran. */
    public static function lastImageCleanup(Node $node): ?string
    {
        $cleanup = $node->operations()->where('command_type', CleanupNodeImages::COMMAND_TYPE)->latest('id')->first();
        if ($cleanup === null) {
            return null;
        }
        $result = $cleanup->result ?? [];
        $details = match (true) {
            $cleanup->status->value === 'succeeded' => sprintf(
                ' Freed %s, removed %d images and %d build containers, kept %d images.',
                formatBytes((int) data_get($result, 'freed_bytes', 0)),
                (int) data_get($result, 'removed_images_count', 0),
                count(data_get($result, 'removed_containers', [])),
                (int) data_get($result, 'kept_images', 0),
            ),
            filled($cleanup->error) => ' '.$cleanup->error,
            default => '',
        };

        return "Last cleanup: {$cleanup->status->value}, {$cleanup->created_at?->diffForHumans()}.{$details}";
    }

    /** Each running build holds a queue worker; a self-hosted Horizon has 4 by default (decision 0035). */
    public static function hasManyBuildSlots(): bool
    {
        return (int) Node::query()->sum('concurrent_builds') >= 3;
    }
}
