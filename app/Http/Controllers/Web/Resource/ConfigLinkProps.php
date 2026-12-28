<?php

namespace App\Http\Controllers\Web\Resource;

use App\Services\ProjectConfig\EnvironmentConfigurationPage;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Database\Eloquent\Model;

/**
 * The coolify.json link of a managed resource for the Svelte pages: the top bar chip
 * (components/project-config/hud-chip.blade.php) and the read-only notice (components/project-config/readonly-notice.blade.php).
 */
final class ConfigLinkProps
{
    /**
     * A user who cannot open "Config as code" gets no URL and no repository details.
     *
     * @return array{isGit: bool, filePath: ?string, repository: ?string, branch: ?string, commit: ?string, url: ?string}|null
     */
    public static function of(Model $resource): ?array
    {
        $configLink = ManagedResources::link($resource);
        if ($configLink === null) {
            return null;
        }
        $url = EnvironmentConfigurationPage::url($configLink->environment, absolute: false);
        if ($url === null) {
            return ['isGit' => $configLink->isGit(), 'filePath' => null, 'repository' => null, 'branch' => null, 'commit' => null, 'url' => null];
        }
        $commit = $configLink->lastAppliedRevision?->commit_sha;

        return [
            'isGit' => $configLink->isGit(),
            'filePath' => $configLink->file_path,
            'repository' => $configLink->repository,
            'branch' => $configLink->branch,
            'commit' => $commit ? substr($commit, 0, 7) : null,
            'url' => $url,
        ];
    }
}
