<?php

namespace App\Support;

use App\Models\Server;

/**
 * The hardware and software details of a server: livewire/server/partials/server-details.blade.php and the General
 * page of the Svelte UI (Web\Server\ServerShowController).
 */
final class ServerDetails
{
    /**
     * @return array<string, string> label => value
     */
    public static function rows(Server $server): array
    {
        $metadata = $server->server_metadata;

        return [
            'Hostname' => (string) ($metadata['hostname'] ?? 'N/A'),
            'Operating system' => (string) ($metadata['os'] ?? 'N/A'),
            'Architecture' => (string) ($metadata['arch'] ?? 'N/A'),
            'Kernel' => (string) ($metadata['kernel'] ?? 'N/A'),
            'CPU cores' => (string) ($metadata['cpus'] ?? 'N/A'),
            'Memory' => isset($metadata['memory_bytes']) ? round($metadata['memory_bytes'] / 1073741824, 1).' GB' : 'N/A',
            'Storage' => isset($metadata['disk_total_bytes'], $metadata['disk_available_bytes'])
                ? formatBytes($metadata['disk_available_bytes']).' available of '.formatBytes($metadata['disk_total_bytes'])
                : 'N/A',
            'Container runtime' => isset($metadata['container_runtime'])
                ? ucfirst($metadata['container_runtime']).(isset($metadata['container_runtime_version']) ? ' '.$metadata['container_runtime_version'] : '')
                : 'N/A',
            'Docker version' => (string) ($server->dockerVersion() ?? 'N/A'),
            'Compose version' => (string) ($server->composeVersion() ?? 'N/A'),
            'Sentinel version' => (string) ($metadata['sentinel_version'] ?? 'N/A'),
            'Up since' => (string) ($metadata['uptime_since'] ?? 'N/A'),
        ];
    }
}
