<?php

namespace App\Livewire\Project\New;

use App\Actions\Node\Build\CreateClusterGitWorkload;
use App\Enums\NodeGitSourceKind;
use App\Models\GiteaApp;
use App\Models\GitlabApp;
use App\Rules\ValidGitBranch;
use App\Traits\CreatesClusterGitApplication;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Throwable;

/** The v4 "Private Repository (with GitLab App)" and "(with Gitea / Forgejo App)" pages for a cluster target. */
class ClusterGitAppPrivateRepository extends Component
{
    use AuthorizesRequests, CreatesClusterGitApplication;

    /** The most pages of repositories or branches that the page reads, like v4. */
    private const MAX_PAGES = 50;

    /** `gitlab-app` or `gitea-app`. */
    #[Locked]
    public string $kind = '';

    public string $current_step = 'sources';

    #[Locked]
    public Collection $sources;

    /** The sources with an http:// URL, which a cluster build cannot use. */
    #[Locked]
    public int $httpSourceCount = 0;

    #[Locked]
    public ?int $selected_source_id = null;

    #[Locked]
    public string $source_name = '';

    public ?int $selected_repository_id = null;

    /** `owner/repository`, or `group/subgroup/project` on GitLab. */
    #[Locked]
    public string $selected_repository_path = '';

    public string $selected_branch_name = 'main';

    /** @var Collection<int, array{id: int, name: string, path: string, default_branch: string}> */
    #[Locked]
    public Collection $repositories;

    #[Locked]
    public Collection $branches;

    public function mount(string $kind): void
    {
        abort_unless(in_array($kind, [NodeGitSourceKind::GITLAB_APP->value, NodeGitSourceKind::GITEA_APP->value], true), 404);
        $this->kind = $kind;
        $this->mountClusterTarget();
        $this->repositories = $this->branches = collect();
        $sources = $this->sourceKind()->query($this->clusterProject()->team_id)->orderBy('name')->get(['id', 'name', 'html_url']);
        $this->sources = $sources->filter(fn (GitlabApp|GiteaApp $source): bool => CreateClusterGitWorkload::sourceUsesHttps($source))->values();
        $this->httpSourceCount = $sources->count() - $this->sources->count();
    }

    public function updatedSelectedRepositoryId(): void
    {
        $this->loadBranches();
    }

    private function sourceKind(): NodeGitSourceKind
    {
        return NodeGitSourceKind::from($this->kind);
    }

    /** The selected source, checked again against the project team on every request. */
    private function source(): GitlabApp|GiteaApp
    {
        return $this->sourceKind()->query($this->clusterProject()->team_id)->findOrFail($this->selected_source_id);
    }

    public function loadRepositories(int $source_id): void
    {
        $this->authorizeClusterCredentials();
        $this->repositories = $this->branches = collect();
        $this->selected_source_id = $source_id;
        $source = $this->source();
        $this->source_name = $source->name;
        try {
            $page = 1;
            do {
                $result = $source instanceof GitlabApp ? loadGitlabRepositories($source, $page) : loadGiteaRepositories($source, $page);
                $this->repositories = $this->repositories->concat(collect($result['repositories'])->map(fn (array $repository): array => [
                    'id' => (int) $repository['id'],
                    'name' => (string) $repository['name'],
                    'path' => (string) ($repository['path_with_namespace'] ?? $repository['full_name']),
                    'default_branch' => (string) ($repository['default_branch'] ?? 'main'),
                ]));
            } while ($result['has_more'] && $page++ < self::MAX_PAGES);
        } catch (Throwable $e) {
            $this->repositories = collect();
            handleError($e, $this);

            return;
        }
        $this->repositories = $this->repositories->sortBy('path')->values();
        $this->selected_repository_id = data_get($this->repositories->first(), 'id');
        $this->current_step = 'repository';
    }

    public function loadBranches(): void
    {
        $this->authorizeClusterCredentials();
        $repository = $this->repositories->firstWhere('id', $this->selected_repository_id);
        $this->selected_repository_path = (string) data_get($repository, 'path');
        $this->branches = collect();
        try {
            $source = $this->source();
            $pageSize = $source instanceof GitlabApp ? 100 : GITEA_PAGE_SIZE;
            $page = 1;
            do {
                $branches = $source instanceof GitlabApp
                    ? loadGitlabBranches($source, (int) $this->selected_repository_id, $page)
                    : loadGiteaBranches($source, $this->selected_repository_path, $page);
                $this->branches = $this->branches->concat($branches);
            } while (count($branches) === $pageSize && $page++ < self::MAX_PAGES);
        } catch (Throwable $e) {
            $this->branches = collect();
            handleError($e, $this);

            return;
        }
        $this->branches = sortBranchesByPriority($this->branches);
        $defaultBranch = data_get($repository, 'default_branch', 'main');
        $this->selected_branch_name = $this->branches->contains('name', $defaultBranch)
            ? $defaultBranch
            : data_get($this->branches, '0.name', 'main');
    }

    public function submit()
    {
        $this->validate([
            'selected_repository_path' => ['required', 'string', 'max:512', 'regex:/^[A-Za-z0-9._-]+(\/[A-Za-z0-9._-]+)+$/', 'not_regex:/(^|\/)\.\.?(\/|$)/'],
            'selected_branch_name' => ['required', 'string', 'max:255', new ValidGitBranch],
            ...$this->clusterBuildRules(),
        ]);
        $source = $this->source();
        $repository = rtrim((string) $source->html_url, '/').'/'.$this->selected_repository_path;

        return $this->createClusterGitApplication($repository, $this->selected_branch_name, $source, 'selected_branch_name');
    }

    public function render()
    {
        return view('livewire.project.new.cluster-git-app-private-repository', [
            'sourceLabel' => $this->sourceKind()->label(),
        ]);
    }
}
