<?php

namespace App\Livewire\Project\New;

use App\Actions\Project\NewResource\BrowseGitApp;
use App\Enums\NodeGitSourceKind;
use App\Models\GiteaApp;
use App\Models\GitlabApp;
use App\Support\ClusterGitForm;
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
        ['sources' => $this->sources, 'httpSourceCount' => $this->httpSourceCount] = ClusterGitForm::appSources($this->sourceKind(), $this->clusterProject()->team_id);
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
            $this->repositories = ClusterGitForm::repositoryOptions(BrowseGitApp::make()->providerRepositories($source));
        } catch (Throwable $e) {
            $this->repositories = collect();
            handleError($e, $this);

            return;
        }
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
            $this->branches = BrowseGitApp::make()->providerBranches($source, $source instanceof GitlabApp ? (int) $this->selected_repository_id : $this->selected_repository_path);
        } catch (Throwable $e) {
            $this->branches = collect();
            handleError($e, $this);

            return;
        }
        $defaultBranch = data_get($repository, 'default_branch', 'main');
        $this->selected_branch_name = $this->branches->contains('name', $defaultBranch)
            ? $defaultBranch
            : data_get($this->branches, '0.name', 'main');
    }

    public function submit()
    {
        $this->validate(ClusterGitForm::gitAppRules());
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
