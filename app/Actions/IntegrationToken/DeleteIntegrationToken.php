<?php

namespace App\Actions\IntegrationToken;

use App\Models\IntegrationToken;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes an integration token that nothing uses and writes the audit log entry. Livewire\Security\IntegrationTokens,
 * Livewire\Security\IntegrationTokenEditor, and Web\Security\IntegrationTokenController authorize `delete` first.
 */
class DeleteIntegrationToken
{
    use AsAction;

    /**
     * @return string|null why the token was not deleted, or null after the delete
     */
    public function handle(IntegrationToken $integrationToken, int $teamId): ?string
    {
        if ($blocker = $integrationToken->deletionBlocker()) {
            return $blocker;
        }

        $uuid = $integrationToken->uuid;
        $name = $integrationToken->name;
        $provider = $integrationToken->provider;
        $integrationToken->delete();

        auditLog('ui.integration_token.deleted', [
            'team_id' => $teamId,
            'integration_token_uuid' => $uuid,
            'integration_token_name' => $name,
            'provider' => $provider,
        ]);

        return null;
    }
}
