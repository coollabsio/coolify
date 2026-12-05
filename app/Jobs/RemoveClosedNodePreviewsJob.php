<?php

namespace App\Jobs;

use App\Actions\Node\Build\CreateClusterGitWorkload;
use App\Actions\Node\RemoveNodePreview;
use App\Enums\NodeWorkloadDesiredState;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\NodeWorkload;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldBeEncrypted;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use RuntimeException;
use Throwable;

/**
 * Removes the previews of closed pull requests of GitHub, GitLab, and Gitea App sources once a day
 * (decision 0025). It is the safety net for a lost close event. A deploy key or a manual webhook
 * has no API credential, so its previews wait for the close event.
 */
class RemoveClosedNodePreviewsJob implements ShouldBeEncrypted, ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable;

    public int $tries = 1;

    public int $timeout = 600;

    public function handle(): void
    {
        NodeWorkload::query()->withoutGlobalScopes()
            ->whereNotNull('preview_of_id')
            ->where(fn ($query) => $query->whereNotNull('github_app_id')->orWhereNotNull('gitlab_app_id')->orWhereNotNull('gitea_app_id'))
            ->where('desired_state', '!=', NodeWorkloadDesiredState::REMOVED)
            ->with(['githubApp', 'gitlabApp', 'giteaApp'])
            ->chunkById(100, function ($previews): void {
                foreach ($previews as $preview) {
                    try {
                        if ($this->pullRequestIsClosed($preview)) {
                            RemoveNodePreview::run($preview);
                        }
                    } catch (Throwable $exception) {
                        report($exception);
                    }
                }
            });
    }

    /** An unknown state, like an API error, keeps the preview. */
    private function pullRequestIsClosed(NodeWorkload $preview): bool
    {
        if ($preview->githubApp instanceof GithubApp) {
            $repository = gitRepositorySlug($preview->git_repository);
            ['data' => $data] = githubApi($preview->githubApp, "/repos/{$repository}/pulls/{$preview->pull_request_id}", throwError: false);

            return data_get($data, 'state') === 'closed';
        }
        try {
            // The repository is a full URL on the instance of the source, like the webhooks match it.
            if ($preview->gitlabApp instanceof GitlabApp && $preview->gitlabApp->isConnected()) {
                $repository = CreateClusterGitWorkload::sourceRepositoryPath($preview->gitlabApp, (string) $preview->git_repository);
                if ($repository === null) {
                    return false;
                }
                $encoded = urlencode($repository);
                ['data' => $data] = gitlabApi($preview->gitlabApp, "/projects/{$encoded}/merge_requests/{$preview->pull_request_id}");

                return in_array(data_get($data, 'state'), ['closed', 'merged'], true);
            }
            if ($preview->giteaApp instanceof GiteaApp && $preview->giteaApp->isConnected()) {
                $repository = CreateClusterGitWorkload::sourceRepositoryPath($preview->giteaApp, (string) $preview->git_repository);
                if ($repository === null) {
                    return false;
                }
                $path = collect(explode('/', $repository, 2))->map(fn (string $part): string => rawurlencode($part))->implode('/');
                ['data' => $data] = giteaApi($preview->giteaApp, "/repos/{$path}/pulls/{$preview->pull_request_id}");

                return data_get($data, 'state') === 'closed';
            }
        } catch (RuntimeException) {
            return false;
        }

        return false;
    }
}
