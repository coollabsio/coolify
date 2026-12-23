<?php

namespace App\Actions\Source;

use App\Models\GithubApp;
use Illuminate\Support\Facades\Http;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Test connection" of a GitHub App source: authenticates as the App and mints an installation token.
 * Used by Livewire\Source\Github\Change and Web\Source\GithubAppController. The caller authorizes `update`.
 */
class TestGithubAppConnection
{
    use AsAction;

    /**
     * @return array{0: 'success'|'error', 1: string} the toast
     */
    public function handle(GithubApp $githubApp): array
    {
        if (! $githubApp->isConnected()) {
            return ['error', 'GitHub App is not fully set up. Please complete installation first.'];
        }

        if (! $githubApp->private_key_id || ! $githubApp->privateKey) {
            return ['error', 'Private Key not found. Please select a valid private key.'];
        }

        $jwt = generateGithubJwt($githubApp);
        $appResponse = Http::GitSource($githubApp->api_url)->withHeaders([
            'Authorization' => "Bearer $jwt",
            'Accept' => 'application/vnd.github+json',
        ])->timeout(10)->get("{$githubApp->api_url}/app");

        if (! $appResponse->successful()) {
            assertGithubClockInSync($appResponse);
            $error = data_get($appResponse->json(), 'message', 'Unknown error');

            return ['error', "Connection failed: {$error}"];
        }

        // Confirm installation credentials can mint an installation access token.
        generateGithubInstallationToken($githubApp);

        $appName = data_get($appResponse->json(), 'name')
            ?? data_get($appResponse->json(), 'slug', 'unknown');

        return ['success', "Connection successful! Authenticated as GitHub App: {$appName}"];
    }
}
