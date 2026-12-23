<?php

namespace App\Actions\Terminal;

use App\Models\Application;
use App\Models\Server;
use App\Models\Service;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;

/**
 * The running containers of a resource that a terminal can open, on servers with terminal access enabled:
 * Livewire Project\Shared\ExecuteContainerCommand::loadContainers() and its Svelte endpoint
 * (Web\Terminal\ContainerTerminalController). The caller authorizes the resource.
 */
class ListTerminalContainers
{
    /**
     * @param  Collection<int, Server>  $servers  The functional servers of the resource (ExecuteContainerCommand::mount()).
     * @return Collection<int, array{server: Server, container: array<string, mixed>}> Sorted by container name.
     */
    public static function run(Model $resource, Collection $servers): Collection
    {
        $containers = collect();
        foreach ($servers as $server) {
            if ($resource instanceof Application) {
                if ($server->isSwarm()) {
                    $found = collect([
                        [
                            'Names' => $resource->uuid.'_'.$resource->uuid,
                        ],
                    ]);
                } else {
                    $found = getCurrentApplicationContainerStatus($server, $resource, includePullrequests: true);
                }
                foreach ($found as $container) {
                    // if container state is running
                    if (data_get($container, 'State') === 'running' && $server->isTerminalEnabled()) {
                        $containers->push([
                            'server' => $server,
                            'container' => $container,
                        ]);
                    }
                }
            } elseif ($resource instanceof Service) {
                $resource->applications()->get()->each(function ($application) use ($resource, $containers) {
                    if ($application->isRunning() && $resource->server->isTerminalEnabled()) {
                        $containers->push([
                            'server' => $resource->server,
                            'container' => [
                                'Names' => data_get($application, 'name').'-'.data_get($resource, 'uuid'),
                            ],
                        ]);
                    }
                });
                $resource->databases()->get()->each(function ($database) use ($resource, $containers) {
                    if ($database->isRunning() && $resource->server->isTerminalEnabled()) {
                        $containers->push([
                            'server' => $resource->server,
                            'container' => [
                                'Names' => data_get($database, 'name').'-'.data_get($resource, 'uuid'),
                            ],
                        ]);
                    }
                });
            } elseif ($resource->isRunning() && $server->isTerminalEnabled()) {
                $containers->push([
                    'server' => $server,
                    'container' => [
                        'Names' => $resource->uuid,
                    ],
                ]);
            }
        }

        // Sort containers alphabetically by name
        return $containers->sortBy(function ($container) {
            return data_get($container, 'container.Names');
        });
    }

    /**
     * The value of a container in the picker: "{server uuid}:{container name}".
     *
     * @param  array{server: Server, container: array<string, mixed>}  $container
     */
    public static function target(array $container): string
    {
        return data_get($container, 'server.uuid').':'.data_get($container, 'container.Names');
    }
}
