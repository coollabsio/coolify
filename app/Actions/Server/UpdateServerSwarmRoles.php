<?php

namespace App\Actions\Server;

use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the Docker Swarm roles of a server (the "Swarm" page). The Livewire page (Livewire\Server\Swarm) and its
 * Svelte version (Web\Server\ServerSwarmController) use this action. The caller authorizes `update` on the server.
 */
class UpdateServerSwarmRoles
{
    use AsAction;

    public const DEPRECATED_MESSAGE = 'Docker Swarm is deprecated and cannot be enabled for new teams.';

    /**
     * @throws \Exception with DEPRECATED_MESSAGE when the team has no Swarm resources
     */
    public function handle(Server $server, bool $isSwarmManager, bool $isSwarmWorker): void
    {
        if (! $server->team->usesSwarm()) {
            throw new \Exception(self::DEPRECATED_MESSAGE);
        }
        $server->settings->is_swarm_manager = $isSwarmManager;
        $server->settings->is_swarm_worker = $isSwarmWorker;
        $changedFields = auditChangedFields($server->settings);
        $server->settings->save();

        if ($changedFields === []) {
            return;
        }

        auditLog('ui.server.settings_updated', [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'changed_fields' => $changedFields,
        ]);
    }
}
