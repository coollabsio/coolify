<?php

namespace App\Livewire\Dashboard;

use App\Actions\Dashboard\LoadClusterMap;
use Illuminate\View\View;
use Livewire\Attributes\Locked;
use Livewire\Component;

/**
 * Read-only infrastructure map on the dashboard: the current team's clusters with their
 * servers (Node models), the applications placed on each server, firewall rules, public
 * ingress, and the team's Docker servers. The map receives plain arrays only, without IPs.
 */
class ClusterMap extends Component
{
    /**
     * @var array{
     *     clusters: list<array{uuid: string, name: string, href: string, firewallHref: string, status: string, statusType: string, servers: list<array{uuid: string, name: string, href: string, status: string, statusType: string, ingress: string, ingressType: string, apps: list<array{uuid: string, name: string, href: ?string, status: string, statusType: string}>}>, rules: list<array{uuid: string, sourceType: string, sourceUuid: string, destinationUuid: string, protocol: string, port: int}>, ingress: list<array{appUuid: string, domains: list<string>, ports: list<int>}>}>,
     *     dockerServers: list<array{uuid: string, name: string, href: string, status: string, statusType: string}>,
     *     dockerServersTotal: int,
     *     serversHref: string,
     * }
     */
    #[Locked]
    public array $map = [];

    /** Whether the cluster stack, and with it the map, is available on this instance. */
    public static function isEnabled(): bool
    {
        return nodesEnabled();
    }

    /** Whether the dashboard offers the map to the current team: the stack is enabled and the team has a cluster. */
    public static function isAvailableForCurrentTeam(): bool
    {
        return LoadClusterMap::isAvailableForCurrentTeam();
    }

    public function mount(): void
    {
        abort_unless(self::isEnabled(), 404);
        $this->refreshMap();
    }

    public function refreshMap(): void
    {
        $this->map = LoadClusterMap::run(currentTeam()->id);
    }

    public function render(): View
    {
        return view('livewire.dashboard.cluster-map');
    }
}
