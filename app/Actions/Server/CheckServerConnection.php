<?php

namespace App\Actions\Server;

use App\Models\Server;
use Illuminate\Http\Exceptions\ThrottleRequestsException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Check connection" on the private key page of a server: one SSH login with the current key. The caller
 * authorizes `update` on the server.
 */
class CheckServerConnection
{
    use AsAction;

    /**
     * @throws ThrottleRequestsException when the team or the IP validated too often
     * @throws \Exception with the message of SetServerPrivateKey::unreachableMessage() when the login fails
     */
    public function handle(Server $server): void
    {
        Server::throttleValidation($server->team_id, $server->ip);
        ['uptime' => $uptime, 'error' => $error] = $server->validateConnection();
        if (! $uptime) {
            throw new \Exception(SetServerPrivateKey::unreachableMessage($error));
        }
    }
}
