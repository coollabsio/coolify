<?php

namespace App\Actions\Terminal;

use App\Models\Server;
use Illuminate\Support\Collection;

/**
 * The targets of the terminal page (Livewire Terminal\Index and Web\Terminal\TerminalController): the reachable
 * servers of the session team with terminal access enabled, and their running containers.
 */
class ListTerminalTargets
{
    /**
     * @return Collection<int, Server>
     */
    public static function servers(): Collection
    {
        return Server::isReachable()->get()->filter(function ($server) {
            return $server->isTerminalEnabled();
        });
    }

    /**
     * @param  iterable<int, Server>  $servers
     * @return Collection<int, array{name: mixed, connection_name: mixed, uuid: string, status: mixed, server: Server, server_uuid: string}>
     */
    public static function containers(iterable $servers): Collection
    {
        return collect($servers)->flatMap(function ($server) {
            if (! $server->isFunctional()) {
                return [];
            }

            return $server->loadAllContainers()->map(function ($container) use ($server) {
                $state = data_get_str($container, 'State')->lower();
                if ($state->contains('running')) {
                    return [
                        'name' => data_get($container, 'Names'),
                        'connection_name' => data_get($container, 'Names'),
                        'uuid' => $server->uuid.':'.data_get($container, 'Names'),
                        'status' => data_get_str($container, 'State')->lower(),
                        'server' => $server,
                        'server_uuid' => $server->uuid,
                    ];
                }

                return null;
            })->filter();
        })->sortBy('name');
    }
}
