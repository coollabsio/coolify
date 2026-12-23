<?php

namespace App\Actions\Server\NewServer;

use App\Models\PrivateKey;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "New key" > "Generate ED25519 / RSA / ML-DSA" of the "Connect a server" form (Livewire\Server\New\ByIp and the Svelte page
 * Web\Server\ServerCreateController). The caller authorizes `create` on PrivateKey.
 */
class GenerateNewServerPrivateKey
{
    use AsAction;

    public const TYPES = PrivateKey::GENERATABLE_TYPES;

    /**
     * @throws NewServerRejected with "Invalid private key type." for another type
     */
    public function handle(string $type, int $teamId): PrivateKey
    {
        if (! in_array($type, self::TYPES, true)) {
            throw new NewServerRejected('Invalid private key type.');
        }

        $keyData = PrivateKey::generateNewKeyPair($type);

        return PrivateKey::createAndStore([
            'name' => $keyData['name'],
            'description' => $keyData['description'],
            'private_key' => $keyData['private_key'],
            'team_id' => $teamId,
        ]);
    }
}
