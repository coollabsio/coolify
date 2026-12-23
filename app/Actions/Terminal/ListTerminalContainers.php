<?php

namespace App\Actions\Terminal;

use App\Actions\Node\RunNodeWorkloadCommand;
use App\Models\Application;
use App\Models\Node;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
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
     * @param  Collection<int, Server>  $servers  The functional servers of the resource (ExecuteContainerCommand::mount()). Empty for a cluster resource.
     * @return Collection<int, array{server: Server|Node, container: array<string, mixed>, workload_uuid?: string, service?: ?string}> Sorted by container name.
     */
    public static function run(Model $resource, Collection $servers): Collection
    {
        $containers = collect();

        // Like a v4 service, a stack offers the running containers of all its services.
        $workloads = match (true) {
            $resource instanceof NodeWorkload => [$resource],
            $resource instanceof NodeStack => $resource->workloads()->get(),
            default => [],
        };
        foreach ($workloads as $workload) {
            foreach (RunNodeWorkloadCommand::runningContainers($workload) as $target) {
                if ($target['node']->is_reachable && $target['node']->is_usable) {
                    $containers->push([
                        'server' => $target['node'],
                        'container' => ['Names' => $target['container']],
                        'workload_uuid' => $workload->uuid,
                        'service' => $workload->stack_service,
                    ]);
                }
            }
        }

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
     * @param  array{server: Server|Node, container: array<string, mixed>}  $container
     */
    public static function target(array $container): string
    {
        return data_get($container, 'server.uuid').':'.data_get($container, 'container.Names');
    }
}
