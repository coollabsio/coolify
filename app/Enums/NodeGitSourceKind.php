<?php

namespace App\Enums;

use App\Actions\Node\Build\IssueNodeGitCredential;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\PrivateKey;
use Illuminate\Database\Eloquent\Builder;

/**
 * The credential that reads the private repository of a cluster application or Git stack
 * (decision 0011). Each kind has its own column, and at most one column is set. Without one,
 * the repository is public.
 */
enum NodeGitSourceKind: string
{
    case GITHUB_APP = 'github-app';
    case GITLAB_APP = 'gitlab-app';
    case GITEA_APP = 'gitea-app';
    case DEPLOY_KEY = 'deploy-key';

    /** The credential columns of node_workloads and node_stacks. */
    public const COLUMNS = ['github_app_id', 'gitlab_app_id', 'gitea_app_id', 'private_key_id'];

    public static function ofSource(GithubApp|GitlabApp|GiteaApp|PrivateKey $source): self
    {
        return match (true) {
            $source instanceof GithubApp => self::GITHUB_APP,
            $source instanceof GitlabApp => self::GITLAB_APP,
            $source instanceof GiteaApp => self::GITEA_APP,
            $source instanceof PrivateKey => self::DEPLOY_KEY,
        };
    }

    /** The kind whose column is set on the application or stack, or null for a public repository. */
    public static function of(NodeWorkload|NodeStack $owner): ?self
    {
        foreach (self::cases() as $kind) {
            if ($owner->{$kind->column()} !== null) {
                return $kind;
            }
        }

        return null;
    }

    /** The source that the application or stack uses, or null for a public repository. */
    public static function sourceOf(NodeWorkload|NodeStack $owner): GithubApp|GitlabApp|GiteaApp|PrivateKey|null
    {
        $kind = self::of($owner);

        return $kind === null ? null : $owner->{$kind->relation()};
    }

    /**
     * Every credential column, with the column of the source set and the others null.
     *
     * @return array<string, ?int>
     */
    public static function attributesFor(GithubApp|GitlabApp|GiteaApp|PrivateKey|null $source): array
    {
        $attributes = array_fill_keys(self::COLUMNS, null);
        if ($source !== null) {
            $attributes[self::ofSource($source)->column()] = $source->id;
        }

        return $attributes;
    }

    public function column(): string
    {
        return match ($this) {
            self::GITHUB_APP => 'github_app_id',
            self::GITLAB_APP => 'gitlab_app_id',
            self::GITEA_APP => 'gitea_app_id',
            self::DEPLOY_KEY => 'private_key_id',
        };
    }

    public function relation(): string
    {
        return match ($this) {
            self::GITHUB_APP => 'githubApp',
            self::GITLAB_APP => 'gitlabApp',
            self::GITEA_APP => 'giteaApp',
            self::DEPLOY_KEY => 'privateKey',
        };
    }

    public function label(): string
    {
        return match ($this) {
            self::GITHUB_APP => 'GitHub App',
            self::GITLAB_APP => 'GitLab App',
            self::GITEA_APP => 'Gitea / Forgejo App',
            self::DEPLOY_KEY => 'deploy key',
        };
    }

    public function description(): string
    {
        return match ($this) {
            self::GITHUB_APP => 'A one-hour installation token for each build',
            self::GITLAB_APP => 'The OAuth token of a GitLab source',
            self::GITEA_APP => 'The OAuth token of a Gitea or Forgejo source',
            self::DEPLOY_KEY => 'A private key of the team, over SSH',
        };
    }

    /** A token kind reads an https:// URL of the host of its source; a deploy key reads an SSH URL. */
    public function usesToken(): bool
    {
        return $this !== self::DEPLOY_KEY;
    }

    /**
     * The sources of this kind that the team can build with.
     *
     * @return Builder<GithubApp>|Builder<GitlabApp>|Builder<GiteaApp>|Builder<PrivateKey>
     */
    public function query(int $teamId): Builder
    {
        return match ($this) {
            self::GITHUB_APP => IssueNodeGitCredential::githubApps($teamId),
            self::GITLAB_APP => IssueNodeGitCredential::gitlabApps($teamId),
            self::GITEA_APP => IssueNodeGitCredential::giteaApps($teamId),
            self::DEPLOY_KEY => IssueNodeGitCredential::privateKeys($teamId),
        };
    }
}
