<?php

namespace App\Actions\Application;

use App\Models\Application;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

class StopApplicationOneServer
{
    use AsAction;

    /**
     * A queued stop (a server that a coolify.json push removed) has nothing to stop on a server that is not functional.
     */
    public function asJob(Application $application, Server $server): void
    {
        if ($server->isFunctional()) {
            $this->handle($application, $server);
        }
    }

    /**
     * @throws \RuntimeException when the server is not functional or a container does not stop
     */
    public function handle(Application $application, Server $server): void
    {
        if ($application->destination->server->isSwarm()) {
            return;
        }
        if (! $server->isFunctional()) {
            throw new \RuntimeException("Server {$server->name} is not functional.");
        }
        $containers = getCurrentApplicationContainerStatus($server, $application, 0);
        $timeout = $application->settings->stopGracePeriodSeconds();

        foreach ($containers as $container) {
            $containerName = data_get($container, 'Names');
            if ($containerName) {
                instant_remote_process(
                    [
                        dockerStopCommand($timeout, escapeshellarg($containerName), $server),
                        dockerRemoveCommand($containerName),
                    ],
                    $server
                );
            }
        }
    }
}
