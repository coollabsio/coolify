<?php

namespace App\Actions\Shared;

use App\Enums\ProxyTypes;
use App\Models\Application;
use App\Models\Server;
use App\Models\Service;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\Maintenance::toggleMaintenance() and its Svelte endpoint (Sections\MaintenanceSection):
 * turns maintenance mode of an application or service on or off and writes the proxy configuration. The caller
 * authorizes `update` on the resource.
 */
class ToggleResourceMaintenance
{
    use AsAction;

    /**
     * Whether a server runs the resource with a supported proxy (Traefik or Caddy, not Swarm).
     */
    public static function isSupported(Application|Service $resource): bool
    {
        return $resource->maintenanceServers()->contains(fn (Server $server) => ! $server->isSwarm()
            && in_array($server->proxyType(), [ProxyTypes::TRAEFIK->value, ProxyTypes::CADDY->value], true));
    }

    /**
     * @return bool Whether maintenance mode is on after the change.
     */
    public function handle(Application|Service $resource): bool
    {
        $resource->is_maintenance_enabled = ! $resource->is_maintenance_enabled;
        $resource->save();
        $resource->syncMaintenancePage();

        return (bool) $resource->is_maintenance_enabled;
    }
}
