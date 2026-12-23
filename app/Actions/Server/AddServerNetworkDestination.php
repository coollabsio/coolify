<?php

namespace App\Actions\Server;

use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Add destination" of a scanned network on the destinations page of a server: a standalone Docker
 * destination, or a Swarm destination on a Swarm server, named "<server name>-<network>". The caller
 * authorizes `update` on the server.
 */
class AddServerNetworkDestination
{
    use AsAction;

    /**
     * @throws \DomainException with "Network already added to this server." when the server has this network already
     */
    public function handle(Server $server, string $network): StandaloneDocker|SwarmDocker
    {
        $isSwarm = $server->isSwarm();
        $existing = $isSwarm ? $server->swarmDockers() : $server->standaloneDockers();
        if ($existing->where('network', $network)->first()) {
            throw new \DomainException('Network already added to this server.');
        }

        $attributes = [
            'name' => $server->name.'-'.$network,
            'network' => $network,
            'server_id' => $server->id,
        ];
        $destination = $isSwarm ? SwarmDocker::create($attributes) : StandaloneDocker::create($attributes);

        auditLog('ui.destination.created', [
            'team_id' => $server->team_id,
            'destination_uuid' => $destination->uuid,
            'destination_name' => $destination->name,
            'destination_type' => $isSwarm ? 'swarm' : 'standalone',
            'server_uuid' => $server->uuid,
        ]);

        return $destination;
    }
}
