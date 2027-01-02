<?php

namespace App\Actions\Server;

use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Switches the SSH key of a server and tests the connection with it. The server keeps the new key only when
 * the connection works. The private key page (Livewire\Server\PrivateKey\Show and its Svelte version
 * Web\Server\ServerPrivateKeyController) and PATCH /servers/{uuid} use this action. The caller authorizes `update` on the server, makes
 * sure that the key belongs to the team of the server, and applies Server::throttleValidation().
 */
class SetServerPrivateKey
{
    use AsAction;

    /**
     * @param  array{ip?: string, port?: int|string, user?: string}  $connection  new connection values to test with the key
     *
     * @throws \Exception with the message of unreachableMessage() when the server does not accept the key
     */
    public function handle(Server $server, PrivateKey $privateKey, array $connection = []): void
    {
        try {
            DB::transaction(function () use ($server, $privateKey, $connection) {
                $server->fill($connection);
                $server->privateKey()->associate($privateKey);
                $server->save();
                ['uptime' => $uptime, 'error' => $error] = $server->validateConnection(justCheckingNewKey: true);
                if (! $uptime) {
                    throw new \Exception(self::unreachableMessage($error));
                }
            });
        } catch (\Exception $e) {
            $server->refresh();
            $server->validateConnection();

            throw $e;
        }
    }

    /**
     * The error toast of a failed connection test, with a link to the SSH documentation. The SSH error is escaped.
     */
    public static function unreachableMessage(?string $error): string
    {
        $sanitizedError = htmlspecialchars($error ?? '', ENT_QUOTES, 'UTF-8');

        return 'Server is not reachable.<br><br>Check this <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/openssh">documentation</a> for further help.<br><br>Error: '.$sanitizedError;
    }
}
