<?php

namespace App\Actions\Application\Preview;

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Validator;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Adds (or configures again) the preview of a pull request and generates its domains (Configure in the pull request
 * list, or a manual Docker Image preview). Used by Livewire Project\Application\Previews and
 * Sections\PreviewDeploymentsSection. The caller authorizes `update`.
 */
class AddApplicationPreview
{
    use AsAction;

    /**
     * Throws a ValidationException for an invalid pull request URL or Docker tag.
     */
    public function handle(Application $application, int $pullRequestId, ?string $pullRequestHtmlUrl = null, ?string $dockerRegistryImageTag = null): ?ApplicationPreview
    {
        self::ensurePullRequestId($pullRequestId);
        self::validateInput($pullRequestHtmlUrl, $dockerRegistryImageTag);
        if ($application->build_pack === 'dockercompose') {
            $found = ApplicationPreview::where('application_id', $application->id)->where('pull_request_id', $pullRequestId)->first();
            if (! $found && ! is_null($pullRequestHtmlUrl)) {
                $found = ApplicationPreview::create([
                    'application_id' => $application->id,
                    'pull_request_id' => $pullRequestId,
                    'pull_request_html_url' => $pullRequestHtmlUrl,
                ]);
                PreviewAudit::record($application, 'ui.application.preview_created', $pullRequestId);
                $found->recordSameRepository(self::isPullRequestFromRepository($application, $pullRequestId));
            }
            $found->generate_preview_fqdn_compose(keepExistingDomains: ! $found->wasRecentlyCreated);
        } else {
            $found = ApplicationPreview::where('application_id', $application->id)->where('pull_request_id', $pullRequestId)->first();
            if (! $found && (! is_null($pullRequestHtmlUrl) || ($application->build_pack === 'dockerimage' && str($dockerRegistryImageTag)->isNotEmpty()))) {
                $found = ApplicationPreview::create([
                    'application_id' => $application->id,
                    'pull_request_id' => $pullRequestId,
                    'pull_request_html_url' => $pullRequestHtmlUrl ?? '',
                    'docker_registry_image_tag' => $dockerRegistryImageTag,
                ]);
                PreviewAudit::record($application, 'ui.application.preview_created', $pullRequestId);
            }
            if ($found && $application->build_pack === 'dockerimage' && str($dockerRegistryImageTag)->isNotEmpty()) {
                SavePreviewDockerTag::run($found, $dockerRegistryImageTag);
            }
            $found->generate_preview_fqdn(generateWithoutApplicationDomain: true, keepExistingDomains: true);
        }
        $application->refresh();

        return $found;
    }

    /**
     * Number 0 stands for the production deployment, so a preview action must not use it.
     */
    public static function ensurePullRequestId(int $pullRequestId): void
    {
        if ($pullRequestId < 1) {
            throw new \InvalidArgumentException('The pull request number must be at least 1.');
        }
    }

    /**
     * The pull request URL and the Docker tag that the browser sends with a preview action.
     */
    public static function validateInput(?string $pullRequestHtmlUrl, ?string $dockerRegistryImageTag): void
    {
        Validator::make([
            'pull_request_html_url' => $pullRequestHtmlUrl,
            'docker_registry_image_tag' => $dockerRegistryImageTag,
        ], [
            'pull_request_html_url' => ['nullable', 'url:http,https', 'max:2048'],
            'docker_registry_image_tag' => ValidationPatterns::dockerImageTagRules(),
        ])->validate();
    }

    /**
     * Asks GitHub whether the branch of the pull request is in the repository of the application, because the
     * browser sends only the number. A pull request from a fork, or one that Coolify cannot check, is not.
     */
    private static function isPullRequestFromRepository(Application $application, int $pullRequestId): bool
    {
        if (! $application->isGithubAppSource()) {
            return false;
        }
        try {
            ['data' => $pullRequest] = githubApi(
                source: $application->source,
                endpoint: '/repos/'.gitRepositorySlug($application->git_repository)."/pulls/{$pullRequestId}",
            );
        } catch (\Throwable) {
            return false;
        }
        $headRepositoryId = data_get($pullRequest, 'head.repo.id');
        $baseRepositoryId = data_get($pullRequest, 'base.repo.id');

        return is_int($headRepositoryId) && $headRepositoryId === $baseRepositoryId;
    }
}
