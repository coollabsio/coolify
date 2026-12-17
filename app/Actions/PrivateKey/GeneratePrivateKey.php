<?php

namespace App\Actions\PrivateKey;

use App\Models\PrivateKey;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "New private key" > "Generate ED25519" / "Generate RSA" of the private key list. Livewire\Security\PrivateKey\Index
 * and Web\Security\PrivateKeyController authorize `create` on PrivateKey first.
 */
class GeneratePrivateKey
{
    use AsAction;

    public const TYPES = ['ed25519', 'rsa'];

    /**
     * @return PrivateKey|null the new key, or null for an unknown type
     */
    public function handle(mixed $type, int $teamId): ?PrivateKey
    {
        if (! in_array($type, self::TYPES, true)) {
            return null;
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
