<?php

namespace App\Actions\Application;

use App\Models\Application;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Moves a git-based application to another Git source (GitHub, GitLab, or Gitea App) of its team or a system-wide
 * source, and reads the id of the repository at the new source. Used by Livewire Project\Application\Source and the
 * Svelte section (Sections\SourceSection). The caller authorizes `update` and `useTeamCredentials`.
 */
class ChangeApplicationSource
{
    use AsAction;

    public const SOURCE_TYPES = [GithubApp::class, GitlabApp::class, GiteaApp::class];

    /**
     * Livewire Source::getSources(): the other connected sources of the team of the application.
     */
    public static function otherSources(Application $application): Collection
    {
        return $application->team()->sources()->filter(function ($source) use ($application) {
            if ($source->id === $application->source_id
                && $source->getMorphClass() === $application->source_type) {
                return false;
            }
            if ($source instanceof GithubApp) {
                return ! is_null($source->app_id);
            }
            if ($source instanceof GitlabApp || $source instanceof GiteaApp) {
                return $source->isConnected();
            }

            return true;
        })->sortBy('name');
    }

    /**
     * @param  class-string  $sourceType  One of SOURCE_TYPES (404 otherwise).
     * @param  (\Closure(): mixed)|null  $afterSourceSaved  Runs right after the source is saved, also when the repository lookup fails later.
     */
    public function handle(Application $application, int $sourceId, string $sourceType, ?\Closure $afterSourceSaved = null): void
    {
        abort_unless(in_array($sourceType, self::SOURCE_TYPES, true), 404);
        $teamId = $application->team()->id;
        $source = $sourceType::query()
            ->where(fn ($query) => $query->where('team_id', $teamId)->orWhere('is_system_wide', true))
            ->findOrFail($sourceId);
        $application->update([
            'source_id' => $source->id,
            'source_type' => $sourceType,
        ]);
        if ($afterSourceSaved !== null) {
            $afterSourceSaved();
        }

        ['repository' => $customRepository] = $application->customRepository();
        $repositorySlug = gitRepositorySlug($customRepository);
        $repository_project_id = null;

        if ($sourceType === GithubApp::class) {
            $repository = githubApi($source, "repos/{$repositorySlug}");
            $repository_project_id = data_get($repository, 'data.id');
        } elseif ($sourceType === GitlabApp::class) {
            if ($source->isConnected()) {
                $encoded = urlencode($repositorySlug);
                $project = gitlabApi($source, "/projects/{$encoded}");
                $repository_project_id = data_get($project, 'data.id');
            }
        } elseif ($sourceType === GiteaApp::class) {
            if ($source->isConnected()) {
                $repositoryPath = collect(explode('/', $repositorySlug, 2))->map(fn ($part) => rawurlencode($part))->implode('/');
                $repository = giteaApi($source, "/repos/{$repositoryPath}");
                $repository_project_id = data_get($repository, 'data.id');
            }
        }

        if (isset($repository_project_id) && $application->repository_project_id !== $repository_project_id) {
            $application->repository_project_id = $repository_project_id;
            $application->save();
        }

        $application->refresh();
    }
}
