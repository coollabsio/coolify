<?php

namespace App\Support;

use App\Actions\Node\Build\CreateClusterGitWorkload;
use App\Actions\Node\CreateLifecycleOperation;
use App\Actions\Node\DeployNodePreview;
use App\Actions\Node\DetermineWorkloadState;
use App\Actions\Node\RemoveNodePreview;
use App\Actions\Node\UpdateNodeWorkloadDomains;
use App\Enums\NodeWorkloadAction;
use App\Enums\NodeWorkloadDesiredState;
use App\Enums\NodeWorkloadState;
use App\Jobs\ManageNodeWorkloadJob;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\NodeContainer;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use RuntimeException;

/**
 * The previews of a Git cluster application (decision 0025), for both UIs: Livewire Project\ClusterApplication\Previews and
 * Sections\ClusterPreviewsSection (Svelte). The caller authorizes the application; preview() also authorizes the preview.
 */
final class ClusterPreviews
{
    public const SETTINGS_SAVED = 'Preview settings updated.';

    public const TEMPLATE_SAVED = 'Preview URL template updated. It applies to new previews.';

    public const DOMAINS_SAVED = 'Preview domains saved. Ingress servers apply them without a redeploy.';

    /** @return array{isPreviewDeploymentsEnabled: bool, isPrDeploymentsPublicEnabled: bool, previewUsesProductionValues: bool, previewUrlTemplate: string} */
    public static function settings(NodeWorkload $workload): array
    {
        return [
            'isPreviewDeploymentsEnabled' => (bool) $workload->preview_deployments_enabled,
            'isPrDeploymentsPublicEnabled' => (bool) $workload->fork_preview_deployments_enabled,
            'previewUsesProductionValues' => $workload->preview_uses_production_values !== false,
            'previewUrlTemplate' => (string) ($workload->preview_url_template ?: NodeWorkload::DEFAULT_PREVIEW_URL_TEMPLATE),
        ];
    }

    /** The product name of the Git source whose pull requests Coolify can list, or null. */
    public static function pullRequestHost(NodeWorkload $workload): ?string
    {
        return match (true) {
            $workload->github_app_id !== null => 'GitHub',
            $workload->gitlab_app_id !== null => 'GitLab',
            $workload->gitea_app_id !== null => 'Gitea',
            default => null,
        };
    }

    /**
     * Saves the template without its spaces, and returns it.
     *
     * @throws ValidationException
     */
    public static function saveUrlTemplate(NodeWorkload $workload, string $template): string
    {
        $template = str_replace(' ', '', $template);
        Validator::make(['previewUrlTemplate' => $template], [
            'previewUrlTemplate' => ['required', 'string', 'max:255', 'regex:/\A[a-z0-9.{}_-]+\z/i', 'regex:/\{\{domain\}\}/', 'regex:/\{\{(pr_id|random)\}\}/'],
        ], [
            'previewUrlTemplate.regex' => 'The template needs the domain placeholder and the pr_id or random placeholder. Use only letters, digits, dots, hyphens, and placeholders.',
        ])->validate();
        $workload->update(['preview_url_template' => $template]);

        return $template;
    }

    /**
     * A manual deploy is the decision of the user, so it gets the values of a same-repository pull request, as in v4.
     *
     * @return array{message: string, domainError: ?string} `domainError` is why the preview has no domain.
     */
    public static function deploy(NodeWorkload $workload, int $number, ?string $url, User $user): array
    {
        ['build' => $build, 'domain_error' => $domainError] = DeployNodePreview::run($workload, $number, null, DeployNodePreview::manualRef($workload, $number), $url, requestedBy: $user);

        return ['message' => self::buildMessage($build->wasRecentlyCreated, $number), 'domainError' => $domainError];
    }

    /** Builds the latest commit of the stored ref again. The domains of the preview stay as they are. */
    public static function redeploy(NodeWorkload $workload, NodeWorkload $preview, User $user): string
    {
        $number = (int) $preview->pull_request_id;
        ['build' => $build] = DeployNodePreview::run(
            $workload,
            $number,
            null,
            $preview->pull_request_ref ?: DeployNodePreview::manualRef($workload, $number),
            $preview->pull_request_url,
            (bool) $preview->pull_request_from_fork,
            $user,
        );

        return self::buildMessage($build->wasRecentlyCreated, $number);
    }

    /** Stops or starts the containers of a preview. */
    public static function queueLifecycle(NodeWorkload $preview, NodeWorkloadAction $action, User $user): string
    {
        $revision = $preview->revisions()->latest('id')->first()
            ?? throw new RuntimeException('The preview has no deployment yet. Redeploy it first.');
        foreach ($preview->nodes()->orderBy('nodes.id')->get() as $node) {
            ManageNodeWorkloadJob::dispatch(CreateLifecycleOperation::run($node, $revision, $action, $user)->id);
        }

        return $action === NodeWorkloadAction::STOP ? 'Stopping the preview.' : 'Starting the preview.';
    }

    public static function delete(NodeWorkload $preview, User $user): string
    {
        RemoveNodePreview::run($preview, $user);

        return "The preview of pull request #{$preview->pull_request_id} is being deleted.";
    }

    /**
     * Saves the comma-separated domains of a preview, and returns the saved text. A URL without a port keeps the container
     * port of the domain at the same position, so editing a host does not change where traffic goes.
     *
     * @throws ValidationException
     */
    public static function saveDomains(NodeWorkload $workload, NodeWorkload $preview, string $domains, User $user): string
    {
        $current = array_values($preview->domain_routes ?? []);
        $fallbackPort = $current[0]['port'] ?? ($workload->health_check_port ?: 80);
        $routes = str($domains)
            ->explode(',')
            ->map(fn (string $url): string => trim($url))
            ->filter()
            ->values()
            ->map(function (string $url, int $index) use ($current, $fallbackPort): array {
                $parts = DomainUrlParts::split(str_contains($url, '://') ? $url : "https://{$url}");

                return [
                    'scheme' => $parts['scheme'],
                    'host' => $parts['host'],
                    'port' => $parts['port'] !== '' ? $parts['port'] : ($current[$index]['port'] ?? $fallbackPort),
                    'path' => $parts['path'],
                    'noindex' => (bool) ($current[$index]['noindex'] ?? false),
                ];
            })
            ->all();

        return self::domainUrls(UpdateNodeWorkloadDomains::run($preview, $routes, $user))->implode(',');
    }

    /**
     * The open pull requests of the repository, read through its GitHub App, GitLab, or Gitea source.
     *
     * @return array{pullRequests: list<array{number: int, title: string, html_url: string, from_fork: bool}>, rateLimitRemaining: ?int}
     */
    public static function openPullRequests(NodeWorkload $workload): array
    {
        if ($workload->githubApp instanceof GithubApp) {
            ['rate_limit_remaining' => $rateLimitRemaining, 'data' => $data] = githubApi(source: $workload->githubApp, endpoint: '/repos/'.gitRepositorySlug($workload->git_repository).'/pulls');

            return self::pullRequestList(collect($data)->map(fn ($pullRequest): array => [
                'number' => (int) data_get($pullRequest, 'number'),
                'title' => (string) data_get($pullRequest, 'title'),
                'html_url' => (string) data_get($pullRequest, 'html_url'),
                'from_fork' => data_get($pullRequest, 'head.repo.id') !== data_get($pullRequest, 'base.repo.id'),
            ]), $rateLimitRemaining);
        }
        $source = $workload->gitlabApp ?? $workload->giteaApp;
        if (! $source instanceof GitlabApp && ! $source instanceof GiteaApp) {
            throw new RuntimeException('Loading pull requests needs a GitHub App, GitLab, or Gitea source.');
        }
        $repository = CreateClusterGitWorkload::sourceRepositoryPath($source, (string) $workload->git_repository)
            ?? throw new RuntimeException('The repository is not under the URL of its source.');
        if ($source instanceof GitlabApp) {
            $encoded = rawurlencode($repository);
            ['data' => $data] = gitlabApi($source, "/projects/{$encoded}/merge_requests?state=opened&per_page=100");

            return self::pullRequestList(collect($data)->map(fn ($mergeRequest): array => [
                'number' => (int) data_get($mergeRequest, 'iid'),
                'title' => (string) data_get($mergeRequest, 'title'),
                'html_url' => (string) data_get($mergeRequest, 'web_url'),
                'from_fork' => data_get($mergeRequest, 'source_project_id') !== data_get($mergeRequest, 'target_project_id'),
            ]));
        }
        $path = collect(explode('/', $repository, 2))->map(fn (string $part): string => rawurlencode($part))->implode('/');
        ['data' => $data] = giteaApi($source, "/repos/{$path}/pulls?state=open&limit=50");

        return self::pullRequestList(collect($data)->map(fn ($pullRequest): array => [
            'number' => (int) data_get($pullRequest, 'number'),
            'title' => (string) data_get($pullRequest, 'title'),
            'html_url' => (string) data_get($pullRequest, 'html_url'),
            'from_fork' => data_get($pullRequest, 'head.repo.id') !== data_get($pullRequest, 'base.repo.id'),
        ]));
    }

    /**
     * @return list<array{uuid: string, number: int, url: ?string, fromFork: bool, removing: bool, state: ?NodeWorkloadState, status: string, statusType: string, containerPresent: bool, domains: string, firstDomain: ?string, latestBuildUuid: ?string}>
     */
    public static function cards(NodeWorkload $workload): array
    {
        $previews = $workload->previews()
            ->with(['nodes', 'builds' => fn ($query) => $query->latest('id')->limit(1)])
            ->orderBy('pull_request_id')
            ->get();
        $withContainer = NodeContainer::query()
            ->whereIn('node_workload_id', $previews->modelKeys())
            ->where('is_managed', true)
            ->distinct()
            ->pluck('node_workload_id')
            ->all();

        return $previews->map(function (NodeWorkload $preview) use ($withContainer): array {
            $node = $preview->nodes->first();
            $state = $node === null ? null : DetermineWorkloadState::run($node, $preview);
            $urls = self::domainUrls($preview);

            return [
                'uuid' => $preview->uuid,
                'number' => (int) $preview->pull_request_id,
                'url' => $preview->pull_request_url,
                'fromFork' => (bool) $preview->pull_request_from_fork,
                'removing' => $preview->desired_state === NodeWorkloadDesiredState::REMOVED,
                'state' => $state,
                'status' => $state === null ? 'Unknown' : str($state->value)->title()->toString(),
                'statusType' => $state?->badgeType() ?? 'neutral',
                'containerPresent' => in_array($preview->id, $withContainer, true),
                'domains' => $urls->implode(','),
                'firstDomain' => $urls->first(),
                'latestBuildUuid' => $preview->builds->first()?->uuid,
            ];
        })->values()->all();
    }

    /** The preview of the application, for a user with the ability on both. */
    public static function preview(NodeWorkload $workload, string $previewUuid, string $ability, User $user): NodeWorkload
    {
        Gate::forUser($user)->authorize($ability, $workload);
        $preview = $workload->previews()->where('uuid', $previewUuid)->firstOrFail();
        Gate::forUser($user)->authorize($ability, $preview);

        return $preview;
    }

    private static function buildMessage(bool $created, int $number): string
    {
        return $created ? "Preview build of pull request #{$number} queued." : "A build of pull request #{$number} is already running.";
    }

    /**
     * @param  Collection<int, array{number: int, title: string, html_url: string, from_fork: bool}>  $pullRequests
     * @return array{pullRequests: list<array{number: int, title: string, html_url: string, from_fork: bool}>, rateLimitRemaining: ?int}
     */
    private static function pullRequestList(Collection $pullRequests, ?int $rateLimitRemaining = null): array
    {
        return ['pullRequests' => $pullRequests->sortBy('number')->values()->all(), 'rateLimitRemaining' => $rateLimitRemaining];
    }

    /** @return Collection<int, string> */
    private static function domainUrls(NodeWorkload $preview): Collection
    {
        return collect($preview->domain_routes ?? [])->map(fn (array $route): string => "{$route['scheme']}://{$route['host']}".($route['path'] ?? ''))->values();
    }
}
