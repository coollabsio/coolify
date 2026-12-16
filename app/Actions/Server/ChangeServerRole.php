<?php

namespace App\Actions\Server;

use App\Enums\ServerRole;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Server role" listbox of the General page of a server. The Livewire page (Livewire\Server\Show) and its
 * Svelte version (Web\Server\ServerShowController) use this action. The caller authorizes `update` on the server.
 */
class ChangeServerRole
{
    use AsAction;

    /**
     * Livewire Show::requestServerRoleChange(): checks the new role. "both" from another role needs a confirmation.
     *
     * @return 'confirm'|'save'
     *
     * @throws \RuntimeException with the message for the user when the role cannot be set
     */
    public function check(Server $server, ServerRole $newRole): string
    {
        $currentRole = $server->settings()->firstOrFail()->effectiveServerRole();

        if ($newRole === ServerRole::DEPLOYMENT && $server->hasEnabledGithubRunners()) {
            throw new \RuntimeException('Disable the GitHub runners before you set this server to deployments only.');
        }

        if ($newRole === ServerRole::BUILD && ! $server->isEmpty()) {
            throw new \RuntimeException('Move or remove the existing resources before you set this server to build only.');
        }

        return $newRole === ServerRole::BOTH && $currentRole !== ServerRole::BOTH ? 'confirm' : 'save';
    }

    /**
     * Livewire Show::saveServerRole() without the form save that follows it: sets the role (not saved yet; the
     * caller saves the settings), and stops Sentinel on a build server.
     *
     * @return bool true when Sentinel was disabled
     */
    public function handle(Server $server, ServerRole $role): bool
    {
        $server->settings->server_role = $role;
        $server->settings->is_build_server = $role === ServerRole::BUILD;
        if ($role === ServerRole::BUILD && $server->isSentinelEnabled()) {
            $server->settings->is_metrics_enabled = false;
            $server->settings->is_sentinel_debug_enabled = false;
            $server->settings->is_sentinel_enabled = false;
            StopSentinel::dispatch($server);

            return true;
        }

        return false;
    }
}
