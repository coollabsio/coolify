<?php

namespace App\Actions\Server;

use App\Models\Server;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Scan networks" on the destinations page of a server: the Docker networks of the server that are not a
 * destination yet (without bridge, host, and none). The caller authorizes `update` on the server and runs it
 * only on a functional server, because it logs in over SSH outside the validation limit.
 */
class ScanServerNetworks
{
    use AsAction;

    /**
     * @return Collection<int, array<string, mixed>> the `docker network ls` rows
     */
    public function handle(Server $server): Collection
    {
        $alreadyAddedNetworks = $server->isSwarm() ? $server->swarmDockers : $server->standaloneDockers;
        $networks = instant_remote_process(['docker network ls --format "{{json .}}"'], $server, false);

        return format_docker_command_output_to_json($networks)->filter(function ($network) {
            return $network['Name'] !== 'bridge' && $network['Name'] !== 'host' && $network['Name'] !== 'none';
        })->filter(function ($network) use ($alreadyAddedNetworks) {
            return ! $alreadyAddedNetworks->contains('network', $network['Name']);
        });
    }
}
