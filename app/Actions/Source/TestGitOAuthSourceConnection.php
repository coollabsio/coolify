<?php

namespace App\Actions\Source;

use App\Models\GiteaApp;
use App\Models\GitlabApp;
use Illuminate\Support\Facades\Http;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Test connection" of a GitLab or Gitea source: refreshes the OAuth token and reads the authenticated user.
 * Used by Livewire\Source\Gitlab\Change, Livewire\Source\Gitea\Change, and Web\Source\GitOAuthSourceController.
 * The caller authorizes `update`.
 */
class TestGitOAuthSourceConnection
{
    use AsAction;

    /**
     * @return array{0: 'success'|'error', 1: string} the toast
     */
    public function handle(GitlabApp|GiteaApp $source): array
    {
        $isGitlab = $source instanceof GitlabApp;
        if (! $source->isConnected()) {
            return ['error', ($isGitlab ? 'GitLab App' : 'Gitea / Forgejo App').' is not connected. Please complete the OAuth flow first.'];
        }

        if ($isGitlab) {
            refreshGitlabToken($source);
            $response = Http::GitLab($source->apiUrlBase(), $source->access_token)->timeout(10)->get('/user');
        } else {
            refreshGiteaToken($source);
            $response = Http::Gitea($source->apiUrlBase(), $source->access_token)->timeout(10)->get('/user');
        }

        if ($response->successful()) {
            $username = data_get($response->json(), $isGitlab ? 'username' : 'login', 'unknown');

            return ['success', "Connection successful! Authenticated as: {$username}"];
        }

        $error = data_get($response->json(), 'message', 'Unknown error');

        return ['error', "Connection failed: {$error}"];
    }
}
