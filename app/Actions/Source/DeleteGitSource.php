<?php

namespace App\Actions\Source;

use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes a GitHub, GitLab, or Gitea source that no application uses. Used by the Livewire source pages
 * (Livewire\Source\*\Change) and their Svelte versions (Web\Source\*). The caller authorizes `delete`.
 */
class DeleteGitSource
{
    use AsAction;

    /**
     * @return string|null the error, or null after the delete
     */
    public function handle(GithubApp|GitlabApp|GiteaApp $source): ?string
    {
        if ($source->applications->isNotEmpty()) {
            return 'This source is being used by an application. Please delete all applications first.';
        }
        $source->delete();

        return null;
    }
}
