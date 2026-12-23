<?php

namespace App\Actions\Source;

use App\Jobs\GithubAppPermissionJob;
use App\Models\GithubApp;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Refetch" on the Permissions tab of a GitHub App source: reads the name and the permissions of the App from GitHub.
 * Used by Livewire\Source\Github\Change and Web\Source\GithubAppController. The caller authorizes `update`.
 */
class CheckGithubAppPermissions
{
    use AsAction;

    /**
     * @return array{0: 'success'|'error', 1: string} the toast
     */
    public function handle(GithubApp $githubApp): array
    {
        // Validate required fields before attempting to fetch permissions
        $missingFields = [];
        if (! $githubApp->app_id) {
            $missingFields[] = 'App ID';
        }
        if (! $githubApp->private_key_id) {
            $missingFields[] = 'Private Key';
        }
        if (! empty($missingFields)) {
            $fieldsList = implode(', ', $missingFields);

            return ['error', "Cannot fetch permissions. Please set the following required fields first: {$fieldsList}"];
        }

        // Verify the private key exists and is accessible
        if (! $githubApp->privateKey) {
            return ['error', 'Private Key not found. Please select a valid private key.'];
        }

        syncGithubAppName($githubApp);

        GithubAppPermissionJob::dispatchSync($githubApp);
        $githubApp->refresh();

        return ['success', 'Github App permissions updated.'];
    }
}
