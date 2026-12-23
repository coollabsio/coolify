<?php

namespace App\Actions\Destination;

use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes a destination: a standalone Docker network is removed from the server first. The Livewire destination
 * page (Livewire\Destination\Show) and its Svelte version (Web\Destination\DestinationShowController) use this
 * action. The caller authorizes `delete`.
 */
class DeleteDestination
{
    use AsAction;

    public const ATTACHED_RESOURCES_ERROR = 'You must delete all resources before deleting this destination.';

    /**
     * @return string|null the error to show when the destination still has resources, else null after the delete
     *
     * @throws \Throwable when the network cannot be removed from the server
     */
    public function handle(StandaloneDocker|SwarmDocker $destination): ?string
    {
        if ($destination->getMorphClass() === StandaloneDocker::class) {
            if ($destination->attachedTo()) {
                return self::ATTACHED_RESOURCES_ERROR;
            }
            app(RemoveStandaloneDockerNetwork::class)->handle($destination);
        }
        $auditContext = UpdateDestination::auditContext($destination);
        $destination->delete();
        auditLog('ui.destination.deleted', $auditContext);

        return null;
    }
}
