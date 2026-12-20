<?php

namespace App\Actions\Server;

use App\Models\PrivateKey;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Generates a new ED25519, RSA, or ML-DSA key pair for the team of a server ("Add" > "Generate ..." on the private key
 * page of a server). The caller authorizes `create` on PrivateKey and `update` on the server.
 */
class GenerateServerPrivateKey
{
    use AsAction;

    public const TYPES = PrivateKey::GENERATABLE_TYPES;

    /**
     * @throws \InvalidArgumentException with "Invalid private key type." for another type
     */
    public function handle(Server $server, string $type): PrivateKey
    {
        if (! in_array($type, self::TYPES, true)) {
            throw new \InvalidArgumentException('Invalid private key type.');
        }

        $keyData = PrivateKey::generateNewKeyPair($type);

        return PrivateKey::createAndStore([
            'name' => $keyData['name'],
            'description' => $keyData['description'],
            'private_key' => $keyData['private_key'],
            'team_id' => $server->team_id,
        ]);
    }
}
