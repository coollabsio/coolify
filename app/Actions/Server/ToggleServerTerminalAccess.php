<?php

namespace App\Actions\Server;

use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Turns the dashboard terminal of a server on or off (the "Terminal access" section of the Security page:
 * Livewire\Server\Security\TerminalAccess and Web\Server\ServerSecurityController). The caller authorizes
 * `update` on the server and confirms the password.
 *
 * @return bool the new state (true: enabled)
 */
class ToggleServerTerminalAccess
{
    use AsAction;

    public function handle(Server $server): bool
    {
        $server->settings->is_terminal_enabled = ! $server->settings->is_terminal_enabled;
        $server->settings->save();

        $enabled = (bool) $server->settings->is_terminal_enabled;
        $status = $enabled ? 'enabled' : 'disabled';
        auditLog("ui.server.terminal_access.{$status}", [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ]);

        return $enabled;
    }
}
