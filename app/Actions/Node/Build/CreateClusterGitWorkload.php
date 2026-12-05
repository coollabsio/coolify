<?php

namespace App\Actions\Node\Build;

use App\Actions\Node\CreateClusterDockerImageWorkload;
use App\Actions\Node\EnsureNodeWorkloadDnsNames;
use App\Actions\Node\QueueNodeClusterNetworkRevision;
use App\Enums\NodeGitSourceKind;
use App\Enums\NodeWorkloadDesiredState;
use App\Enums\NodeWorkloadSourceType;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * Creates a cluster application that Coolify builds from a Git repository:
 * a public one, or a private one through a GitHub App, a GitLab or Gitea source,
 * or a deploy key of the project team (decision 0011). It has no revision until the first build succeeds. After the
 * first Git application of a cluster, the next network revision starts BuildKit on the builder Nodes.
 */
class CreateClusterGitWorkload
{
    use AsAction;

    public function handle(
        Project $project,
        Environment $environment,
        NodeCluster $cluster,
        NodeWorkloadSourceType $sourceType,
        string $repository,
        string $branch,
        User $requestedBy,
        ?Node $targetNode = null,
        ?string $name = null,
        ?string $baseDirectory = null,
        ?string $dockerfileLocation = null,
        GithubApp|GitlabApp|GiteaApp|PrivateKey|null $credential = null,
        ?string $publishDirectory = null,
    ): NodeWorkload {
        if (! $sourceType->builds()) {
            throw new RuntimeException('A Git application needs a build type.');
        }
        if ($environment->project_id !== $project->id || $cluster->team_id !== $project->team_id) {
            throw new RuntimeException('The environment or cluster does not belong to this project.');
        }
        CreateClusterDockerImageWorkload::ensureMayCreate($requestedBy, $environment, $targetNode);
        self::ensureSource($project, $repository, $credential);
        if (! $cluster->acceptsNewResources()) {
            throw new RuntimeException('The cluster network is not ready.');
        }

        $buildsAreNew = ! $cluster->runsBuilds();
        $workload = DB::transaction(function () use ($project, $environment, $cluster, $sourceType, $repository, $branch, $targetNode, $name, $baseDirectory, $dockerfileLocation, $credential, $publishDirectory, $requestedBy): NodeWorkload {
            // A build runs on a builder of the architecture of the Node (decision 0020).
            $node = CreateClusterDockerImageWorkload::placementNode($cluster, $targetNode, $cluster->builderArchitectures(), $requestedBy);
            $workload = NodeWorkload::query()->create([
                'team_id' => $project->team_id,
                'project_id' => $project->id,
                'environment_id' => $environment->id,
                'name' => filled($name) ? trim($name) : CreateClusterDockerImageWorkload::uniqueName($environment, self::defaultName($repository)),
                'desired_state' => NodeWorkloadDesiredState::STOPPED,
                'source_type' => $sourceType,
                'git_repository' => $repository,
                'git_branch' => $branch,
                ...NodeGitSourceKind::attributesFor($credential),
                'base_directory' => filled($baseDirectory) ? trim($baseDirectory, ' /') : null,
                'dockerfile_location' => $sourceType === NodeWorkloadSourceType::DOCKERFILE && filled($dockerfileLocation) ? ltrim(trim($dockerfileLocation), '/') : null,
                'publish_directory' => $sourceType === NodeWorkloadSourceType::STATIC ? self::publishDirectory($publishDirectory) : null,
            ]);
            $workload->nodes()->attach($node);
            EnsureNodeWorkloadDnsNames::run($node);

            return $workload->refresh();
        });
        if ($buildsAreNew) {
            QueueNodeClusterNetworkRevision::run($cluster);
        }

        return $workload;
    }

    /**
     * The source must belong to the project team, and the stored URL never carries a credential:
     * a token reads an https:// URL on the host of its source, a deploy key an SSH URL.
     */
    public static function ensureSource(Project $project, string $repository, GithubApp|GitlabApp|GiteaApp|PrivateKey|null $credential): void
    {
        $isHttps = str_starts_with($repository, 'https://');
        if ($isHttps && (parse_url($repository, PHP_URL_USER) !== null || parse_url($repository, PHP_URL_PASS) !== null)) {
            throw new RuntimeException('Remove the user name and password from the repository URL.');
        }
        if ($credential === null) {
            if (! $isHttps) {
                throw new RuntimeException('A public repository needs an https:// URL.');
            }

            return;
        }
        $kind = NodeGitSourceKind::ofSource($credential);
        if (! $kind->query($project->team_id)->whereKey($credential->id)->exists()) {
            throw new RuntimeException("The {$kind->label()} is not available to this project team.");
        }
        if (! $kind->usesToken()) {
            if ($isHttps) {
                throw new RuntimeException('A deploy key needs an SSH repository URL.');
            }

            return;
        }
        if (! $isHttps) {
            throw new RuntimeException("A {$kind->label()} needs an https:// repository URL.");
        }
        if (! self::sourceUsesHttps($credential)) {
            throw new RuntimeException("Cluster builds need a {$kind->label()} with an https:// source URL.");
        }
        // The builder sends the token to the host of the repository, so it must be the host of the source.
        $sourceOrigin = self::origin((string) $credential->html_url);
        if (self::origin($repository) !== $sourceOrigin) {
            throw new RuntimeException("The repository must be on the host of the {$kind->label()} ({$sourceOrigin}).");
        }
        $repositoryPath = self::sourceRepositoryPath($credential, $repository);
        if ($repositoryPath === null || ! str_contains($repositoryPath, '/')) {
            throw new RuntimeException('The repository must be a repository URL under '.rtrim((string) $credential->html_url, '/').'.');
        }
        self::ensureOwnerAllowed($credential, $repositoryPath);
    }

    /**
     * The owner limit of a GitLab or Gitea source (its group or organizations) also covers the
     * repositories that applications and stacks read already, so a narrower limit stops their builds.
     */
    public static function ensureOwnerAllowed(GithubApp|GitlabApp|GiteaApp $source, string $repositoryPath): void
    {
        $ownerAllowed = match (true) {
            $source instanceof GiteaApp => $source->allowsRepositoryOwner(strstr($repositoryPath, '/', true) ?: null),
            $source instanceof GitlabApp => $source->allowsRepositoryNamespace(str_contains($repositoryPath, '/') ? substr($repositoryPath, 0, strrpos($repositoryPath, '/')) : null),
            default => true,
        };
        if (! $ownerAllowed) {
            throw new RuntimeException('The '.NodeGitSourceKind::ofSource($source)->label().' is limited to repositories of other owners.');
        }
    }

    public static function sourceUsesHttps(GithubApp|GitlabApp|GiteaApp $source): bool
    {
        return str_starts_with(strtolower((string) $source->html_url), 'https://');
    }

    /**
     * The repository path under the URL of the source, without `.git`, or null when the URL is not
     * under it: `https://git.example.com/gitea/acme/web.git` becomes `acme/web` for the source
     * `https://git.example.com/gitea`.
     */
    public static function sourceRepositoryPath(GithubApp|GitlabApp|GiteaApp $source, string $repository): ?string
    {
        if (self::origin($repository) !== self::origin((string) $source->html_url)) {
            return null;
        }
        $sourcePath = trim((string) parse_url((string) $source->html_url, PHP_URL_PATH), '/');
        $path = trim((string) parse_url($repository, PHP_URL_PATH), '/');
        if ($sourcePath !== '') {
            if (! str_starts_with(strtolower($path).'/', strtolower($sourcePath).'/')) {
                return null;
            }
            $path = substr($path, strlen($sourcePath) + 1);
        }
        $path = (string) preg_replace('/\.git$/i', '', $path);
        $segments = explode('/', $path);
        if ($path === '' || array_intersect($segments, ['', '.', '..']) !== []) {
            return null;
        }

        return $path;
    }

    /** `https://git.example.com:3000/acme/web` becomes `git.example.com:3000`. */
    private static function origin(string $url): string
    {
        $parts = parse_url($url);

        return strtolower(($parts['host'] ?? '').(isset($parts['port']) ? ':'.$parts['port'] : ''));
    }

    /** The stored publish directory of a Static application: `/dist/` becomes `dist`, and the base directory (empty, `/`, or `.`) is null. */
    public static function publishDirectory(?string $value): ?string
    {
        $directory = trim((string) $value, ' /');

        return $directory === '' || $directory === '.' ? null : $directory;
    }

    /** `https://github.com/acme/web-app.git` becomes `web-app`. */
    public static function defaultName(string $repository): string
    {
        $path = (string) parse_url($repository, PHP_URL_PATH);
        $name = preg_replace('/\.git$/', '', basename(rtrim($path, '/'))) ?: 'app';

        return str($name)->slug()->limit(60, '')->toString() ?: 'app';
    }
}
