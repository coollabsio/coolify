<?php

namespace App\Actions\Project\NewResource;

use App\Data\RepositoryDetectionResult;
use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Rules\ValidGitBranch;
use App\Services\RepositoryDetector;
use Illuminate\Support\Facades\Validator;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Smart Scan of the "New resource" page: clones the repository on the server and finds Dockerfiles, Compose files, and
 * env files. App\Traits\HasRepositoryDetection (Livewire) and its Svelte version (Web\Project\ResourceCreateController)
 * use this action. The caller authorizes the user (`create` on the environment, placeResource on the server).
 */
class ScanRepository
{
    use AsAction;

    public function handle(Application $application, string $baseDirectory, Server $server): RepositoryDetectionResult
    {
        return (new RepositoryDetector($application, $baseDirectory, $server))->detect();
    }

    public static function validate(?string $branch, ?string $baseDirectory): void
    {
        Validator::make([
            'branch' => $branch,
            'base_directory' => $baseDirectory ?? '/',
        ], [
            'branch' => ['required', new ValidGitBranch],
            'base_directory' => ['required', 'string', 'regex:~^/?(?:[a-zA-Z0-9_.-]+/)*[a-zA-Z0-9_.-]*$~', 'not_regex:~(^|/)\.\.?(/|$)~'],
        ])->validate();
    }

    /**
     * Builds an application that is not saved, only to generate the clone command for the scan.
     */
    public static function unsavedApplication(string $repository, string $branch, GithubApp|GitlabApp|GiteaApp|null $source = null, ?PrivateKey $privateKey = null): Application
    {
        $application = (new Application)->forceFill([
            'git_repository' => $repository,
            'git_branch' => $branch,
            'git_commit_sha' => 'HEAD',
            'private_key_id' => $privateKey?->id,
        ]);
        $application->setRelation('settings', (new ApplicationSetting)->forceFill([
            'is_git_shallow_clone_enabled' => true,
            'is_git_submodules_enabled' => false,
        ]));
        $application->setRelation('source', $source);
        $application->setRelation('private_key', $privateKey);

        return $application;
    }

    /**
     * The variables of each env file as a plain ['KEY' => 'value'] map for the import form.
     *
     * @return array<string, array<string, string>>
     */
    public static function parsedEnvFiles(RepositoryDetectionResult $result): array
    {
        $parsedEnvFiles = [];
        foreach ($result->envFiles as $filename => $content) {
            $parsed = $content !== null ? parseEnvFormatToArray($content) : [];
            // parseEnvFormatToArray returns ['KEY' => ['value' => ..., 'comment' => ...]].
            $parsedEnvFiles[$filename] = collect($parsed)
                ->map(fn ($item) => is_array($item) ? (string) ($item['value'] ?? '') : (string) $item)
                ->all();
        }

        return $parsedEnvFiles;
    }
}
