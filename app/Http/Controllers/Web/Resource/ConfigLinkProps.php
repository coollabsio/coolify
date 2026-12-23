<?php

namespace App\Http\Controllers\Web\Resource;

use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Database\Eloquent\Model;

/**
 * The coolify.json link of a managed resource for the Svelte pages: the top bar chip
 * (components/project-config/hud-chip.blade.php) and the read-only notice (components/project-config/readonly-notice.blade.php).
 */
final class ConfigLinkProps
{
    /**
     * @return array{isGit: bool, filePath: ?string, repository: ?string, branch: ?string, commit: ?string, url: string}|null
     */
    public static function of(Model $resource): ?array
    {
        $configLink = ManagedResources::link($resource);
        if ($configLink === null) {
            return null;
        }
        $environment = $configLink->environment;
        $commit = $configLink->lastAppliedRevision?->commit_sha;

        return [
            'isGit' => $configLink->isGit(),
            'filePath' => $configLink->file_path,
            'repository' => $configLink->repository,
            'branch' => $configLink->branch,
            'commit' => $commit ? substr($commit, 0, 7) : null,
            'url' => route('project.environment.configuration', ['project_uuid' => $environment->project->uuid, 'environment_uuid' => $environment->uuid], absolute: false),
        ];
    }
}
