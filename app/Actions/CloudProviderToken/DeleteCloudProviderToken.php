<?php

namespace App\Actions\CloudProviderToken;

use App\Models\CloudProviderToken;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes a cloud provider token that no server uses and writes the audit log entry.
 * Livewire\Security\CloudProviderToken\Show and Web\Security\CloudTokenController authorize `delete` first.
 */
class DeleteCloudProviderToken
{
    use AsAction;

    /**
     * @return string|null why the token was not deleted, or null after the delete
     */
    public function handle(CloudProviderToken $cloudProviderToken): ?string
    {
        if ($cloudProviderToken->hasServers()) {
            $serverCount = $cloudProviderToken->serverCount();

            return "Cannot delete this token. It is used by {$serverCount} server(s), or a server delete that uses it is still running. Reassign those servers to a different token, or try again when the delete is done.";
        }

        auditLog('ui.cloud_token.deleted', [
            'team_id' => $cloudProviderToken->team_id,
            'cloud_token_uuid' => $cloudProviderToken->uuid,
            'cloud_token_name' => $cloudProviderToken->name,
            'provider' => $cloudProviderToken->provider,
        ]);

        $cloudProviderToken->delete();

        return null;
    }
}
