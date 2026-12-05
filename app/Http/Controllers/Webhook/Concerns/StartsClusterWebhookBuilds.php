<?php

namespace App\Http\Controllers\Webhook\Concerns;

use App\Actions\Node\Build\CreateClusterGitWorkload;
use App\Actions\Node\Build\StartNodeBuild;
use App\Actions\Node\DeployNodePreview;
use App\Actions\Node\RemoveNodePreview;
use App\Enums\NodeGitSourceKind;
use App\Enums\NodeWorkloadDesiredState;
use App\Jobs\DeployNodeStackJob;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Scopes\VisibleThroughAccessGrants;
use App\Support\PullRequestWebhook;
use App\Support\WatchPaths;
use Carbon\CarbonImmutable;
use Carbon\CarbonInterface;
use Closure;
use Illuminate\Http\Response;
use Illuminate\Support\Collection;
use Throwable;

/**
 * Starts builds of cluster applications from Git push webhooks (decision 0011), and deploys or
 * removes their previews from pull request events (decision 0025). The matching rules and secret
 * checks are the v4 ones. The controller also uses MatchesManualWebhookApplications. A matched
 * service of a stack from Git deploys its whole stack at the pushed commit, once for each stack
 * (decision 0023). The watch paths of an application skip a build only when Coolify knows every
 * changed file of the event and no file matches (decision 0033). Null changed files are unknown.
 */
trait StartsClusterWebhookBuilds
{
    private const WATCH_PATHS_SKIPPED = 'Changed files do not match watch paths.';

    /** @var list<int> The stacks that this webhook request deployed or stored its commit for. */
    private array $clusterWebhookStackIds = [];

    /**
     * Builds the cluster applications of the repository and branch whose manual webhook
     * secret of the provider passes the check. A failed check gives the unauthenticated
     * failure payload, so the v4 failure throttling counts it.
     *
     * @param  'github'|'gitlab'|'bitbucket'|'gitea'  $provider
     * @param  Closure(string): bool  $secretMatches
     * @param  mixed  $payload  The push payload, for the changed files.
     * @return Collection<int, array<string, mixed>>
     */
    protected function startManualWebhookClusterBuilds(string $provider, string $fullName, string $branch, ?string $commit, bool $skipDeploy, Closure $secretMatches, mixed $payload): Collection
    {
        $changedFiles = $this->clusterPushChangedFiles($provider, $payload);

        return $this->clusterWebhookWorkloads($fullName, $branch)->map(
            fn (NodeWorkload $workload): array => $this->manualClusterWebhookSecretFailure($provider, $workload, $fullName, $secretMatches)
                ?? $this->startClusterWebhookBuild($workload, $commit, $skipDeploy, $provider, 'manual', fn (): ?Collection => $changedFiles, $payload));
    }

    /**
     * The head before the push and the time of the pushed commit, so a late or redelivered push of
     * an older commit does not build (StartNodeBuild::isOlderCommit()). Null when the payload has none.
     *
     * @return array{0: ?string, 1: ?CarbonInterface}
     */
    private static function clusterPushOrder(mixed $payload, ?string $commit): array
    {
        $before = data_get($payload, 'before') ?? data_get($payload, 'push.changes.0.old.target.hash');
        $before = is_string($before) && preg_match('/\A[0-9a-f]{7,64}\z/i', $before) === 1 && preg_match('/\A0+\z/', $before) !== 1 ? $before : null;
        $commits = data_get($payload, 'commits');
        $time = data_get($payload, 'head_commit.timestamp')
            ?? (is_array($commits) ? data_get(collect($commits)->firstWhere('id', $commit), 'timestamp') : null)
            ?? data_get($payload, 'push.changes.0.new.target.date');
        try {
            $time = is_string($time) && $time !== '' ? CarbonImmutable::parse($time) : null;
        } catch (Throwable) {
            $time = null;
        }

        return [$before, $time];
    }

    /**
     * The changed files of a manual push webhook, or null when the payload does not list every
     * changed file: no commit list, a new branch, a forced push (GitHub), or fewer commits than the
     * push has (GitLab sends at most 20, Gitea a page). Bitbucket sends no file list.
     *
     * @param  'github'|'gitlab'|'bitbucket'|'gitea'  $provider
     * @return Collection<int, string>|null
     */
    protected function clusterPushChangedFiles(string $provider, mixed $payload): ?Collection
    {
        $commits = data_get($payload, 'commits');
        $before = data_get($payload, 'before');
        $total = data_get($payload, match ($provider) {
            'gitlab' => 'total_commits_count',
            'gitea' => 'total_commits',
            default => null,
        });
        $unknown = $provider === 'bitbucket'
            || ! is_array($commits)
            || ! is_string($before) || preg_match('/\A0+\z/', $before) === 1
            || ($provider === 'github' && (data_get($payload, 'forced') === true || data_get($payload, 'created') === true))
            || (in_array($provider, ['gitlab', 'gitea'], true) && (! is_int($total) || $total > count($commits)));

        return $unknown ? null : $this->webhookPushChangedFiles($payload);
    }

    /**
     * Deploys or removes the previews of the cluster applications of the repository whose manual
     * webhook secret of the provider passes the check. A deploy matches the base branch of the pull
     * request; a close matches each branch, as in v4.
     *
     * @param  'github'|'gitlab'|'bitbucket'|'gitea'  $provider
     * @param  Closure(string): bool  $secretMatches
     * @return Collection<int, array<string, mixed>>
     */
    protected function startManualWebhookClusterPreviews(string $provider, string $fullName, PullRequestWebhook $pullRequest, Closure $secretMatches): Collection
    {
        return $this->clusterWebhookWorkloads($fullName, $pullRequest->closes ? null : $pullRequest->baseBranch)->map(
            fn (NodeWorkload $workload): array => $this->manualClusterWebhookSecretFailure($provider, $workload, $fullName, $secretMatches)
                ?? $this->handleClusterPullRequest($workload, $pullRequest, $pullRequest->skipDeploy, $provider, 'manual', fn (): ?Collection => null));
    }

    /**
     * Deploys or removes the previews of the cluster applications that read the repository through
     * this GitHub App. As in v4, the head commit message can also skip the deploy.
     *
     * @return Collection<int, array<string, mixed>>
     */
    protected function startGithubAppClusterPreviews(GithubApp $githubApp, string $fullName, PullRequestWebhook $pullRequest): Collection
    {
        $workloads = $this->clusterWebhookWorkloads($fullName, $pullRequest->closes ? null : $pullRequest->baseBranch, ['github_app_id' => $githubApp->id])
            ->filter(fn (NodeWorkload $workload): bool => self::isSourceAppRepository($githubApp, $workload, $fullName))
            ->values();
        $skipDeploy = $pullRequest->skipDeploy;
        if ($workloads->isNotEmpty() && ! $pullRequest->closes && ! $skipDeploy && $pullRequest->commitSha !== null) {
            [$owner, $repo] = explode('/', $fullName, 2);
            $skipDeploy = self::shouldSkipDeployAny([getGithubCommitMessage($githubApp, $owner, $repo, $pullRequest->commitSha)]);
        }
        $changedFiles = self::onceOnly(function () use ($githubApp, $fullName, $pullRequest): ?Collection {
            [$owner, $repo] = explode('/', $fullName, 2);
            $files = match ($pullRequest->action) {
                'synchronize' => $pullRequest->beforeSha !== null && $pullRequest->afterSha !== null
                    ? getGithubCommitRangeFiles($githubApp, $owner, $repo, $pullRequest->beforeSha, $pullRequest->afterSha)
                    : null,
                'opened', 'reopened' => getGithubPullRequestFiles($githubApp, $owner, $repo, $pullRequest->number),
                default => null,
            };

            return $files === null ? null : collect($files);
        });

        return $workloads->map(fn (NodeWorkload $workload): array => $this->handleClusterPullRequest($workload, $pullRequest, $skipDeploy, 'github', 'app', $changedFiles));
    }

    /**
     * Builds the cluster applications that read the repository through this GitHub App.
     * The caller has verified the signature of the App.
     *
     * @param  Closure(): ?Collection<int, string>  $changedFiles  The files of the compare API, read once for the webhook.
     * @return Collection<int, array<string, mixed>>
     */
    protected function startGithubAppClusterBuilds(GithubApp $githubApp, mixed $fullName, string $branch, ?string $commit, bool $skipDeploy, Closure $changedFiles): Collection
    {
        $fullName = $this->manualWebhookRepositoryFullName($fullName);
        if ($fullName === null) {
            return collect();
        }

        return $this->clusterWebhookWorkloads($fullName, $branch, ['github_app_id' => $githubApp->id])
            ->filter(fn (NodeWorkload $workload): bool => self::isSourceAppRepository($githubApp, $workload, $fullName))
            ->values()
            ->map(fn (NodeWorkload $workload): array => $this->startClusterWebhookBuild($workload, $commit, $skipDeploy, 'github', 'app', $changedFiles, request()->all()));
    }

    /**
     * Builds the cluster applications that read the repository through this GitLab or Gitea App.
     * The caller has verified the token or signature of the App.
     *
     * @param  ?Collection<int, string>  $changedFiles  Null when the payload does not list every changed file.
     * @return Collection<int, array<string, mixed>>
     */
    protected function startSourceAppClusterBuilds(GitlabApp|GiteaApp $app, mixed $fullName, string $branch, ?string $commit, bool $skipDeploy, ?Collection $changedFiles): Collection
    {
        $fullName = $this->manualWebhookRepositoryFullName($fullName);
        if ($fullName === null) {
            return collect();
        }
        $kind = NodeGitSourceKind::ofSource($app);

        return $this->clusterWebhookWorkloads($fullName, $branch, [$kind->column() => $app->id])
            ->filter(fn (NodeWorkload $workload): bool => self::isSourceAppRepository($app, $workload, $fullName))
            ->values()
            ->map(fn (NodeWorkload $workload): array => $this->startClusterWebhookBuild($workload, $commit, $skipDeploy, self::sourceAppProvider($kind), 'app', fn (): ?Collection => $changedFiles, request()->all()));
    }

    /**
     * Deploys or removes the previews of the cluster applications that read the repository through
     * this GitLab or Gitea App. A deploy matches the base branch; a close matches each branch, as in v4.
     *
     * @return Collection<int, array<string, mixed>>
     */
    protected function startSourceAppClusterPreviews(GitlabApp|GiteaApp $app, mixed $fullName, PullRequestWebhook $pullRequest): Collection
    {
        $fullName = $this->manualWebhookRepositoryFullName($fullName);
        if ($fullName === null) {
            return collect();
        }
        $kind = NodeGitSourceKind::ofSource($app);

        return $this->clusterWebhookWorkloads($fullName, $pullRequest->closes ? null : $pullRequest->baseBranch, [$kind->column() => $app->id])
            ->filter(fn (NodeWorkload $workload): bool => self::isSourceAppRepository($app, $workload, $fullName))
            ->values()
            ->map(fn (NodeWorkload $workload): array => $this->handleClusterPullRequest($workload, $pullRequest, $pullRequest->skipDeploy, self::sourceAppProvider($kind), 'app', fn (): ?Collection => null));
    }

    /**
     * An App webhook names its repository relative to the source, so the repository URL of the
     * application must be exactly that repository under the URL of the source.
     */
    private static function isSourceAppRepository(GithubApp|GitlabApp|GiteaApp $app, NodeWorkload $workload, string $fullName): bool
    {
        $path = CreateClusterGitWorkload::sourceRepositoryPath($app, (string) $workload->git_repository);

        return $path !== null && mb_strtolower($path) === mb_strtolower($fullName);
    }

    /** @return 'gitlab'|'gitea' */
    private static function sourceAppProvider(NodeGitSourceKind $kind): string
    {
        return $kind === NodeGitSourceKind::GITLAB_APP ? 'gitlab' : 'gitea';
    }

    /**
     * The closure calls the reader at most once and then returns the same result, so a webhook
     * reads the changed files from the provider API only when an application has watch paths.
     *
     * @template T
     *
     * @param  Closure(): T  $reader
     * @return Closure(): T
     */
    protected static function onceOnly(Closure $reader): Closure
    {
        $read = false;
        $value = null;

        return function () use ($reader, &$read, &$value): mixed {
            if (! $read) {
                $value = $reader();
                $read = true;
            }

            return $value;
        };
    }

    /**
     * The response of a manual webhook that matched no v4 application: the cluster
     * payloads, or the unauthenticated response when nothing matched or authorized.
     *
     * @param  Collection<int, array<string, mixed>>  $payloads
     */
    protected function clusterOnlyManualWebhookResponse(Collection $payloads, string $failureKey, string $attempt): Response
    {
        return $payloads->isEmpty()
            ? $this->unauthenticatedManualWebhookResponse($failureKey, $attempt)
            : $this->manualWebhookResponse($payloads, $failureKey, $attempt);
    }

    /**
     * @param  array<string, int>  $source  The credential column and ID of the App that signed the webhook, empty for a manual webhook.
     * @return Collection<int, NodeWorkload>
     */
    private function clusterWebhookWorkloads(string $fullName, ?string $branch, array $source = []): Collection
    {
        // A webhook has no actor, so access grants do not apply. The secret or the App decides.
        $query = NodeWorkload::query()
            ->withoutGlobalScope(VisibleThroughAccessGrants::class)
            ->whereNull('database_type')
            // A preview is never a webhook target (decision 0025): events match its parent.
            ->whereNull('preview_of_id');
        if ($branch !== null) {
            $query->where('git_branch', $branch);
        }
        foreach ($source as $column => $id) {
            $query->where($column, $id);
        }

        $workloads = $this->manualWebhookApplications($query, $fullName)
            ->filter(fn (NodeWorkload $workload): bool => $workload->buildsFromGit())
            ->values();

        // Turning Nodes off blocks new cluster work, so webhooks build only v4 applications.
        return $workloads->isEmpty() || nodesEnabled() ? $workloads : collect();
    }

    /**
     * The unauthenticated failure payload when the manual webhook secret of the workload is
     * missing or does not match, else null.
     *
     * @param  Closure(string): bool  $secretMatches
     * @return ?array<string, mixed>
     */
    private function manualClusterWebhookSecretFailure(string $provider, NodeWorkload $workload, string $fullName, Closure $secretMatches): ?array
    {
        $secret = $workload->{"manual_webhook_secret_{$provider}"};
        if (filled($secret) && $secretMatches($secret)) {
            return null;
        }
        auditLogWebhookFailure($provider, blank($secret) ? 'webhook_secret_missing' : 'invalid_signature', [
            'workload_uuid' => $workload->uuid,
            'workload_name' => $workload->name,
            'repository' => $fullName,
            'mode' => 'manual',
        ]);

        return $this->unauthenticatedManualWebhookFailurePayload();
    }

    /**
     * A close removes the preview also when previews are off. A deploy follows the settings of
     * the parent, the fork checks of the provider (decision 0025), and the watch paths of the
     * parent (decision 0033).
     *
     * @param  Closure(): ?Collection<int, string>  $changedFiles
     * @return array<string, mixed>
     */
    private function handleClusterPullRequest(NodeWorkload $parent, PullRequestWebhook $pullRequest, bool $skipDeploy, string $provider, string $mode, Closure $changedFiles): array
    {
        $result = ['application_uuid' => $parent->uuid, 'application_name' => $parent->name, 'pull_request_id' => $pullRequest->number];
        $context = ['provider' => $provider, 'mode' => $mode, 'workload_uuid' => $parent->uuid, 'pull_request_id' => $pullRequest->number];
        if ($pullRequest->closes) {
            $preview = $parent->previews()->withoutGlobalScopes()->where('pull_request_id', $pullRequest->number)->first();
            if ($preview === null) {
                return [...$result, 'status' => 'skipped', 'message' => 'This pull request has no preview.'];
            }
            if ($preview->desired_state === NodeWorkloadDesiredState::REMOVED) {
                return [...$result, 'status' => 'skipped', 'message' => 'The preview is already being removed.', 'preview_uuid' => $preview->uuid];
            }
            RemoveNodePreview::run($preview);
            auditLog('webhook.preview.removed', [...$context, 'preview_uuid' => $preview->uuid]);

            return [...$result, 'status' => 'success', 'message' => 'Preview removed.', 'preview_uuid' => $preview->uuid];
        }

        $skipReason = match (true) {
            ! $parent->canHavePreviews() => 'Only a Git application can have previews.',
            ! $parent->preview_deployments_enabled => 'Preview deployments are off for this application.',
            $pullRequest->refusal !== null => $pullRequest->refusal,
            $pullRequest->fromFork && ! $parent->fork_preview_deployments_enabled => 'The pull request is from a fork, and preview deployments of forks are off for this application.',
            $skipDeploy => 'The pull request title or its head commit contains [skip cd] or [skip ci].',
            filled($parent->watch_paths) && ! WatchPaths::triggers($parent->watch_paths, $changedFiles()) => self::WATCH_PATHS_SKIPPED,
            default => null,
        };
        if ($skipReason !== null) {
            return [...$result, 'status' => 'skipped', 'message' => $skipReason];
        }
        // A late or redelivered event of an older commit neither cancels nor follows the newer build.
        $existing = $pullRequest->commitSha === null ? null : $parent->previews()->withoutGlobalScopes()->where('pull_request_id', $pullRequest->number)->first();
        if ($existing !== null && StartNodeBuild::isOlderCommit($existing, $pullRequest->commitSha, $pullRequest->beforeSha)) {
            return [...$result, 'status' => 'skipped', 'message' => StartNodeBuild::OLDER_COMMIT, 'preview_uuid' => $existing->uuid];
        }

        try {
            ['preview' => $preview, 'build' => $build, 'domain_error' => $domainError] = DeployNodePreview::run(
                $parent, $pullRequest->number, $pullRequest->commitSha, $pullRequest->ref, $pullRequest->url, $pullRequest->fromFork,
            );
        } catch (Throwable $exception) {
            return [...$result, 'status' => 'failed', 'message' => $exception->getMessage()];
        }
        $result = [...$result, 'preview_uuid' => $preview->uuid, 'build_uuid' => $build->uuid];
        if (! $build->wasRecentlyCreated) {
            return [...$result, 'status' => 'skipped', 'message' => 'A build of this commit is already running.'];
        }
        auditLog('webhook.preview.queued', [...$context, 'preview_uuid' => $preview->uuid, 'build_uuid' => $build->uuid, 'commit' => $pullRequest->commitSha, 'from_fork' => $pullRequest->fromFork]);

        return [...$result, 'status' => 'success', 'message' => 'Preview build queued.', ...($domainError === null ? [] : ['domain_error' => $domainError])];
    }

    /**
     * @param  Closure(): ?Collection<int, string>  $changedFiles
     * @param  mixed  $payload  The push payload, for the order of pushes.
     * @return array<string, mixed>
     */
    private function startClusterWebhookBuild(NodeWorkload $workload, ?string $commit, bool $skipDeploy, string $provider, string $mode, Closure $changedFiles, mixed $payload = null): array
    {
        $result = ['application_uuid' => $workload->uuid, 'application_name' => $workload->name];
        if ($skipDeploy) {
            return [...$result, 'status' => 'skipped', 'message' => 'All commits contain [skip cd] or [skip ci]. Skipping deployment.'];
        }
        if (! $workload->nodes()->exists()) {
            return [...$result, 'status' => 'failed', 'message' => 'This application is not placed on any server.'];
        }

        if ($workload->node_stack_id !== null) {
            return $this->startClusterWebhookStackDeploy($workload, $commit, $provider, $mode);
        }

        if (! $workload->is_auto_deploy_enabled) {
            return [...$result, 'status' => 'skipped', 'message' => 'Deployments disabled.'];
        }
        if (filled($workload->watch_paths) && ! WatchPaths::triggers($workload->watch_paths, $changedFiles())) {
            return [...$result, 'status' => 'skipped', 'message' => self::WATCH_PATHS_SKIPPED];
        }

        [$beforeSha, $commitTime] = self::clusterPushOrder($payload, $commit);
        try {
            $build = StartNodeBuild::run($workload, null, $commit, fromWebhook: true, beforeSha: $beforeSha, commitTime: $commitTime);
        } catch (Throwable $exception) {
            return [...$result, 'status' => $exception->getMessage() === StartNodeBuild::OLDER_COMMIT ? 'skipped' : 'failed', 'message' => $exception->getMessage()];
        }
        if (! $build->wasRecentlyCreated) {
            return [...$result, 'status' => 'skipped', 'message' => 'A build of this commit is already queued or running.', 'build_uuid' => $build->uuid];
        }

        auditLog('webhook.build.queued', [
            'provider' => $provider,
            'mode' => $mode,
            'workload_uuid' => $workload->uuid,
            'workload_name' => $workload->name,
            'build_uuid' => $build->uuid,
            'commit' => $commit,
        ]);

        return [...$result, 'status' => 'success', 'message' => $build->is_waiting ? 'Build queued. It starts when the running build ends.' : 'Build queued.', 'build_uuid' => $build->uuid];
    }

    /**
     * Queues one deploy of the stack of the service. The other matched services of the stack in
     * the same push are skipped. When a deploy of the stack is queued or running, the pushed
     * commit waits on the stack (only the latest), and the stack deploys it after that deploy ends.
     *
     * @return array<string, mixed>
     */
    private function startClusterWebhookStackDeploy(NodeWorkload $workload, ?string $commit, string $provider, string $mode): array
    {
        $stack = NodeStack::query()->withoutGlobalScopes()->find($workload->node_stack_id);
        if ($stack === null) {
            return ['application_uuid' => $workload->uuid, 'application_name' => $workload->name, 'status' => 'failed', 'message' => 'The stack of this application does not exist.'];
        }
        $result = ['stack_uuid' => $stack->uuid, 'stack_name' => $stack->name];
        if (in_array($stack->id, $this->clusterWebhookStackIds, true)) {
            return [...$result, 'status' => 'skipped', 'message' => 'This push deploys the stack once.'];
        }
        $this->clusterWebhookStackIds[] = $stack->id;
        $queued = NodeStack::query()->withoutGlobalScopes()
            ->whereKey($stack->id)
            ->where(fn ($query) => $query->whereNull('deploy_status')->orWhereNotIn('deploy_status', ['queued', 'deploying']))
            ->update(['deploy_status' => 'queued', 'deploy_error' => null]);
        if ($queued === 1 && ! DeployNodeStackJob::dispatchUnique($stack->id, null, $commit)) {
            // The queued or running deploy sets the status itself.
            NodeStack::query()->withoutGlobalScopes()->whereKey($stack->id)->where('deploy_status', 'queued')
                ->update(['deploy_status' => $stack->deploy_status, 'deploy_error' => $stack->deploy_error]);
            $queued = 0;
        }
        if ($queued === 0) {
            if ($commit === null) {
                return [...$result, 'status' => 'skipped', 'message' => 'A deployment of this stack is already queued or running.'];
            }
            NodeStack::query()->withoutGlobalScopes()->whereKey($stack->id)->update(['pending_commit_sha' => $commit]);
            // The deploy may have ended since the check above: then this deploys the commit now.
            DeployNodeStackJob::deployPendingCommit($stack->id);

            return [...$result, 'status' => 'queued', 'message' => 'Deploys after the running deployment.'];
        }
        auditLog('webhook.stack_deploy.queued', [
            'provider' => $provider,
            'mode' => $mode,
            'stack_uuid' => $stack->uuid,
            'stack_name' => $stack->name,
            'workload_uuid' => $workload->uuid,
            'commit' => $commit,
        ]);

        return [...$result, 'status' => 'success', 'message' => 'Stack deployment queued. Each service with build: builds first.'];
    }
}
