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
 * source, and reads the id of the repository at the new source (resolveGitSourceRepository()); a failed lookup throws after the source is saved. Used by Livewire Project\Application\Source and the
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
        // The repository ID of the old source is wrong at the new source; it is read again below.
        $application->update([
            'source_id' => $source->id,
            'source_type' => $sourceType,
            'repository_project_id' => null,
        ]);
        $application->refresh();
        if ($afterSourceSaved !== null) {
            $afterSourceSaved();
        }

        $repository = resolveGitSourceRepository($source, (string) $application->git_repository);
        $application->update(['repository_project_id' => $repository['repository_project_id']]);
        $application->refresh();
    }
}
