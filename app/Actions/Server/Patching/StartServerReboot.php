<?php

namespace App\Actions\Server\Patching;

use App\Actions\Server\RebootServer;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Reboots a server from the patching pages, with an audit entry. The caller authorizes `update` on the server.
 */
class StartServerReboot
{
    use AsAction;

    public const STARTED_MESSAGE = 'Reboot started. The server is back in a few minutes, and Coolify then checks it again.';

    public function handle(Server $server): void
    {
        ServerPatching::ensureManagedHere($server);
        try {
            RebootServer::run($server);
        } catch (\Throwable $e) {
            ServerPatching::audit($server, 'reboot_requested', ['result' => 'failed', 'error' => class_basename($e)], 'error');

            throw $e;
        }
        ServerPatching::audit($server, 'reboot_requested', ['result' => 'started']);
    }
}
