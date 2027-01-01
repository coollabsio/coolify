<?php

namespace App\Actions\RegistryCredential;

use App\Models\RegistryCredential;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes a registry credential, or returns the reason why it cannot be deleted. Livewire\Security\RegistryCredentials
 * and its Svelte version (Web\Security\RegistryCredentialController) use it. The caller authorizes.
 */
class DeleteRegistryCredential
{
    use AsAction;

    public function handle(RegistryCredential $credential): ?string
    {
        if ($blocker = $credential->deletionBlocker()) {
            return $blocker;
        }

        $credential->delete();
        auditLog('ui.registry_credential.deleted', [
            'team_id' => $credential->team_id,
            'registry_credential_uuid' => $credential->uuid,
            'registry' => $credential->registry,
        ]);

        return null;
    }
}
