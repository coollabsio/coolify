<?php

namespace App\Actions\Server;

use App\Models\Application;
use App\Models\Server;
use App\Services\ClusterMove\ClusterMoveForward;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The effects that the "Delete server" confirmation lists. Livewire\Server\Delete and its Svelte version
 * (Web\Server\ServerDangerController) show these lines. They are text.
 */
class BuildServerDeleteActions
{
    use AsAction;

    /**
     * @param  Collection<int, Application>  $detachedApplications
     * @return list<string>
     */
    public function handle(Server $server, Collection $detachedApplications): array
    {
        $actions = $server->isTransferredAway()
            ? ['This server and the records of its resources will be permanently deleted from this Coolify instance. Nothing on the server changes.']
            : ['This server will be permanently deleted from Coolify.'];
        $forwardedHosts = ClusterMoveForward::forwardedHostsOn($server);
        if ($forwardedHosts !== []) {
            $actions[] = 'The proxy of this server forwards domains of resources that moved to a cluster: '.implode(', ', $forwardedHosts).'. Clients with an old DNS answer get an error.';
        }
        foreach ($detachedApplications as $application) {
            $actions[] = "Application {$application->name} will be removed from this server and will keep running on ".data_get($application, 'destination.server.name').'.';
        }

        return $actions;
    }
}
