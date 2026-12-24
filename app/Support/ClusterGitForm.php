<?php

namespace App\Support;

use App\Actions\Node\Build\CreateClusterGitApplication;
use App\Actions\Node\Build\CreateClusterGitWorkload;
use App\Enums\NodeGitSourceKind;
use App\Enums\NodeWorkloadSourceType;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\User;
use App\Rules\ValidGitBranch;
use App\Rules\ValidGitRepositoryUrl;
use App\Services\NodeStack\NodeStackGitSource;
use Illuminate\Support\Collection;
use Illuminate\Validation\Rule;

/**
 * The build options of the "New resource" forms that build a Git repository on a cluster: the defaults, the validation
 * rules, and the repository URLs. The Livewire forms (Livewire\Project\New\Cluster*) and their Svelte version
 * (Web\Project\ResourceCreateController) use it.
 */
class ClusterGitForm
{
    private const OPTIONAL_DIRECTORY = ['nullable', 'string', 'max:512', 'regex:/^\/?[A-Za-z0-9._\/-]*$/', 'not_regex:/(^|\/)\.\.(\/|$)/'];

    private const OPTIONAL_FILE = ['nullable', 'string', 'max:512', 'regex:/^\/?[A-Za-z0-9._\/-]+$/', 'not_regex:/(^|\/)\.\.(\/|$)/'];

    /** @return array<string, string> */
    public static function defaults(): array
    {
        return [
            'build_pack' => 'railpack',
            'base_directory' => '/',
            'dockerfileLocation' => 'Dockerfile',
            'publishDirectory' => '',
            'composeLocation' => NodeStackGitSource::DEFAULT_COMPOSE_LOCATION,
            'stackPlacement' => 'one',
        ];
    }

    /** @return array<string, mixed> */
    public static function buildRules(): array
    {
        return [
            'deploymentTarget' => ClusterTargets::valueRules(),
            'build_pack' => ['required', Rule::in(array_column(NodeWorkloadSourceType::gitBuildPackOptions(withCompose: true), 'value'))],
            'base_directory' => self::OPTIONAL_DIRECTORY,
            'dockerfileLocation' => self::OPTIONAL_FILE,
            'publishDirectory' => self::OPTIONAL_DIRECTORY,
            'composeLocation' => self::OPTIONAL_FILE,
            // Where the services of a Compose stack run: `one` server, or `spread` across the cluster.
            'stackPlacement' => ['required', Rule::in(['one', 'spread'])],
        ];
    }

    /** @return array<string, mixed> The rules of a public repository, with the property names of ClusterGitRepository. */
    public static function publicRules(): array
    {
        ['build_pack' => $buildPack, 'base_directory' => $baseDirectory] = $rules = self::buildRules();
        unset($rules['build_pack'], $rules['base_directory']);

        return [
            'repository' => ['required', 'string', 'max:2048', 'starts_with:https://', new ValidGitRepositoryUrl(allowSSH: false)],
            'branch' => self::branchRules(),
            'buildPack' => $buildPack,
            'baseDirectory' => $baseDirectory,
            'name' => ValidationPatterns::nameRules(required: false),
            ...$rules,
        ];
    }

    /** @return array<string, string> */
    public static function publicMessages(): array
    {
        return ['repository.starts_with' => 'Use the https:// URL of a public repository.'];
    }

    /** @return array<string, mixed> The repository of a GitHub App. */
    public static function githubRules(): array
    {
        return [
            'selected_repository_owner' => ['required', 'string', 'regex:/^[a-zA-Z0-9\-_]+$/'],
            'selected_repository_repo' => ['required', 'string', 'regex:/^[a-zA-Z0-9\-_\.]+$/'],
            'selected_branch_name' => self::branchRules(),
            ...self::buildRules(),
        ];
    }

    /** @return array<string, mixed> The repository of a GitLab or Gitea source. */
    public static function gitAppRules(): array
    {
        return [
            'selected_repository_path' => ['required', 'string', 'max:512', 'regex:/^[A-Za-z0-9._-]+(\/[A-Za-z0-9._-]+)+$/', 'not_regex:/(^|\/)\.\.?(\/|$)/'],
            'selected_branch_name' => self::branchRules(),
            ...self::buildRules(),
        ];
    }

    /** @return array<string, mixed> */
    public static function deployKeyRules(): array
    {
        return [
            'repository_url' => ['required', 'string', 'max:2048', new ValidGitRepositoryUrl],
            'branch' => self::branchRules(),
            ...self::buildRules(),
        ];
    }

    /** @return array<string, string> */
    public static function deployKeyAttributes(): array
    {
        return ['repository_url' => 'Repository', 'branch' => 'Branch'];
    }

    /**
     * Creates the application or stack of a validated form. CreateClusterGitApplication authorizes the user and reads the
     * branch with the credential first, so a missing access fails here and not at the first build.
     *
     * @param  array{0: NodeCluster, 1: ?Node}  $target  ClusterTargets::resolve() of the deployment target
     * @param  array{build_pack: string, base_directory: ?string, dockerfileLocation: ?string, publishDirectory: ?string, composeLocation: ?string, stackPlacement: string, name?: ?string}  $input
     */
    public static function create(Project $project, Environment $environment, array $target, User $user, string $repository, string $branch, array $input, GithubApp|GitlabApp|GiteaApp|PrivateKey|null $credential = null): NodeWorkload|NodeStack
    {
        [$cluster, $targetNode] = $target;

        return CreateClusterGitApplication::run($project, $environment, $cluster, $targetNode, $input['build_pack'], $repository, $branch, $user, $credential, [
            'name' => $input['name'] ?? null,
            'base_directory' => $input['base_directory'],
            'dockerfile_location' => $input['dockerfileLocation'],
            'publish_directory' => $input['publishDirectory'],
            'compose_location' => $input['composeLocation'],
            'spread' => $input['stackPlacement'] === 'spread',
        ]);
    }

    /**
     * The GitLab or Gitea sources of the team that a cluster build can use, and the number of sources with an http:// URL,
     * which it cannot use.
     *
     * @return array{sources: Collection<int, GitlabApp|GiteaApp>, httpSourceCount: int}
     */
    public static function appSources(NodeGitSourceKind $kind, int $teamId): array
    {
        $sources = $kind->query($teamId)->orderBy('name')->get(['id', 'name', 'html_url']);
        $https = $sources->filter(fn (GitlabApp|GiteaApp $source): bool => CreateClusterGitWorkload::sourceUsesHttps($source))->values();

        return ['sources' => $https, 'httpSourceCount' => $sources->count() - $https->count()];
    }

    /**
     * The repositories of a GitLab or Gitea source (BrowseGitApp::providerRepositories()) by path: `owner/repository`, or
     * `group/subgroup/project` on GitLab.
     *
     * @return Collection<int, array{id: int, name: string, path: string, default_branch: string}>
     */
    public static function repositoryOptions(Collection $repositories): Collection
    {
        return $repositories->map(fn (array $repository): array => [
            'id' => (int) $repository['id'],
            'name' => (string) $repository['name'],
            'path' => (string) ($repository['path_with_namespace'] ?? $repository['full_name']),
            'default_branch' => (string) ($repository['default_branch'] ?? 'main'),
        ])->sortBy('path')->values();
    }

    /** Like v4, `https://host/owner/repo` becomes `git@host:owner/repo.git`; SSH URLs stay as they are. */
    public static function sshUrl(string $url): string
    {
        if (str_starts_with($url, 'ssh://') || parseScpStyleGitUrl($url) !== null) {
            return $url;
        }
        $host = (string) parse_url($url, PHP_URL_HOST);
        $segments = array_slice(explode('/', trim((string) parse_url($url, PHP_URL_PATH), '/')), 0, 2);

        return str("git@{$host}:".implode('/', $segments))->finish('.git')->toString();
    }

    /** @return list<mixed> */
    private static function branchRules(): array
    {
        return ['required', 'string', 'max:255', new ValidGitBranch];
    }
}
