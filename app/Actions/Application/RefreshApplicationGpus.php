<?php

namespace App\Actions\Application;

use App\Models\Application;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Collects the GPUs of the servers of an application again (Refresh GPUs on the Advanced page). Used by Livewire
 * Project\Application\Advanced and the Svelte section (Sections\AdvancedSection). Needs `update` on every server.
 */
class RefreshApplicationGpus
{
    use AsAction;

    /**
     * @return array{0: 'success'|'error', 1: string} The toast type and message.
     */
    public function handle(Application $application): array
    {
        $servers = $application->maintenanceServers();
        foreach ($servers as $server) {
            Gate::authorize('update', $server);
        }
        $functionalServers = $servers->filter(fn ($server) => $server->isFunctional());
        if ($functionalServers->isEmpty()) {
            return ['error', 'Validate the server connection before you refresh GPUs.'];
        }

        $failed = $functionalServers->reject(fn ($server) => $server->gatherServerMetadata())->pluck('name');
        $application->unsetRelation('destination')->unsetRelation('additional_servers');
        if ($failed->isNotEmpty()) {
            return ['error', 'Could not collect GPUs from '.$failed->implode(', ').'. Check the application logs for the remote command output.'];
        }

        return ['success', 'GPUs refreshed.'];
    }
}
