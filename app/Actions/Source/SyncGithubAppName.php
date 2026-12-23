<?php

namespace App\Actions\Source;

use App\Models\GithubApp;
use App\Models\PrivateKey;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Sync name" of a GitHub App source: reads the App name (slug) from GitHub with the App ID and the private key of
 * the form. Used by Livewire\Source\Github\Change and Web\Source\GithubAppController. The caller authorizes `update`.
 */
class SyncGithubAppName
{
    use AsAction;

    /**
     * @return array{0: 'success'|'error'|'info', 1: string, 2: string|null} the toast and the new name (kebab case)
     */
    public function handle(GithubApp $githubApp, ?int $appId, ?int $privateKeyId): array
    {
        if (! $appId) {
            return ['error', 'App ID is required before synchronizing the GitHub App name.', null];
        }

        if (! PrivateKey::where('team_id', $githubApp->team_id)->find($privateKeyId)) {
            return ['error', 'No private key found for this GitHub App.', null];
        }

        // Set the pending values only after the checks: a later call in the same request can save or delete the model.
        $githubApp->app_id = $appId;
        $githubApp->private_key_id = $privateKeyId;
        $githubApp->unsetRelation('privateKey');

        $appSlug = syncGithubAppName($githubApp, true);

        if ($appSlug) {
            return ['success', 'GitHub App name and private key name synchronized successfully.', (string) str($appSlug)->kebab()];
        }

        return ['info', 'Could not find App Name (slug) in GitHub response.', null];
    }
}
