<?php

namespace App\Actions\Node\Build;

use App\Enums\NodeGitSourceKind;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\PrivateKey;
use App\Support\NodeImages;
use Illuminate\Database\Eloquent\Builder;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * The Git credential of one build of a private repository, as the fields of
 * the `image.build` request: a new GitHub App installation token (valid for
 * one hour), the refreshed OAuth token of a GitLab or Gitea source with its
 * HTTPS user name, or the deploy key. Empty for a public repository. It checks
 * again that the source belongs to the team of the workload. Do not store
 * the result. Builder Nodes need {@see NodeImages::PRIVATE_GIT_BUILD_CAPABILITY}.
 */
class IssueNodeGitCredential
{
    use AsAction;

    /** The HTTPS user name of a GitLab OAuth token. Gitea accepts it too. */
    public const OAUTH_USERNAME = 'oauth2';

    /** @return array{git_https_token?: string, git_https_username?: string, git_ssh_private_key?: string} */
    public function handle(NodeWorkload|NodeStack $owner): array
    {
        $kinds = array_values(array_filter(NodeGitSourceKind::cases(), fn (NodeGitSourceKind $kind): bool => $owner->{$kind->column()} !== null));
        if (count($kinds) > 1) {
            throw new RuntimeException('The resource has more than one Git source. Keep one.');
        }
        $kind = $kinds[0] ?? null;
        if ($kind === null) {
            return [];
        }
        $source = $kind->query((int) $owner->team_id)->find($owner->{$kind->column()})
            ?? throw new RuntimeException("The {$kind->label()} of this resource is not available to its team anymore.");
        // forSource() passes an unsaved resource after ensureSource() checked the repository.
        if ($owner->exists && ($source instanceof GitlabApp || $source instanceof GiteaApp)) {
            CreateClusterGitWorkload::ensureOwnerAllowed($source, CreateClusterGitWorkload::sourceRepositoryPath($source, (string) $owner->git_repository)
                ?? throw new RuntimeException('The repository of this resource is not under the URL of its '.$kind->label().' anymore.'));
        }

        return match ($kind) {
            NodeGitSourceKind::GITHUB_APP => ['git_https_token' => $source->installationToken()],
            NodeGitSourceKind::GITLAB_APP => ['git_https_token' => generateGitlabCloneToken($source), 'git_https_username' => self::OAUTH_USERNAME],
            NodeGitSourceKind::GITEA_APP => ['git_https_token' => generateGiteaCloneToken($source), 'git_https_username' => self::OAUTH_USERNAME],
            NodeGitSourceKind::DEPLOY_KEY => ['git_ssh_private_key' => $source->private_key],
        };
    }

    /**
     * The credential of a source before an application or stack uses it.
     *
     * @return array{git_https_token?: string, git_https_username?: string, git_ssh_private_key?: string}
     */
    public static function forSource(int $teamId, GithubApp|GitlabApp|GiteaApp|PrivateKey|null $source): array
    {
        return self::run(new NodeWorkload(['team_id' => $teamId, ...NodeGitSourceKind::attributesFor($source)]));
    }

    /**
     * The GitHub Apps that a team can build with: its own and the system-wide ones, like v4. The
     * public GitHub source and Apps without an installation cannot issue a token.
     *
     * @return Builder<GithubApp>
     */
    public static function githubApps(int $teamId): Builder
    {
        return GithubApp::query()
            ->where(fn (Builder $query) => $query->where('team_id', $teamId)->orWhere('is_system_wide', true))
            ->where('is_public', false)
            ->whereNotNull('app_id')
            ->whereNotNull('installation_id')
            ->whereNotNull('private_key_id');
    }

    /**
     * The connected GitLab sources that a team can build with: its own and the system-wide ones, like v4.
     *
     * @return Builder<GitlabApp>
     */
    public static function gitlabApps(int $teamId): Builder
    {
        return GitlabApp::query()
            ->where(fn (Builder $query) => $query->where('team_id', $teamId)->orWhere('is_system_wide', true))
            ->where('is_public', false)
            ->whereNotNull('access_token');
    }

    /**
     * The connected Gitea / Forgejo sources that a team can build with: its own and the system-wide ones, like v4.
     *
     * @return Builder<GiteaApp>
     */
    public static function giteaApps(int $teamId): Builder
    {
        return GiteaApp::query()
            ->where(fn (Builder $query) => $query->where('team_id', $teamId)->orWhere('is_system_wide', true))
            ->where('is_public', false)
            ->whereNotNull('access_token');
    }

    /**
     * The deploy keys that a team can build with: its own private keys, like v4.
     *
     * @return Builder<PrivateKey>
     */
    public static function privateKeys(int $teamId): Builder
    {
        return PrivateKey::query()
            ->where('team_id', $teamId)
            ->when(! isDev(), fn (Builder $query) => $query->where('id', '!=', 0));
    }
}
