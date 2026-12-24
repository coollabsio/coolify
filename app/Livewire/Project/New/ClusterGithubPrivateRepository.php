<?php

namespace App\Livewire\Project\New;

use App\Actions\Node\Build\IssueNodeGitCredential;
use App\Actions\Project\NewResource\BrowseGitApp;
use App\Models\GithubApp;
use App\Support\ClusterGitForm;
use App\Traits\CreatesClusterGitApplication;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Throwable;

/** The v4 "Private Repository (with GitHub App)" page for a cluster target. */
class ClusterGithubPrivateRepository extends Component
{
    use AuthorizesRequests, CreatesClusterGitApplication;

    public string $current_step = 'github_apps';

    public Collection $github_apps;

    #[Locked]
    public ?int $selected_github_app_id = null;

    #[Locked]
    public string $github_app_name = '';

    #[Locked]
    public string $github_app_installation_path = '';

    public ?int $selected_repository_id = null;

    public string $selected_repository_owner = '';

    public string $selected_repository_repo = '';

    public string $selected_branch_name = 'main';

    public Collection $repositories;

    public Collection $branches;

    public function mount(): void
    {
        $this->mountClusterTarget();
        $this->repositories = $this->branches = collect();
        $this->github_apps = IssueNodeGitCredential::githubApps($this->clusterProject()->team_id)->orderBy('name')->get();
    }

    public function updatedSelectedRepositoryId(): void
    {
        $this->loadBranches();
    }

    /** The selected App, checked again against the project team on every request. */
    private function githubApp(): GithubApp
    {
        return IssueNodeGitCredential::githubApps($this->clusterProject()->team_id)->findOrFail($this->selected_github_app_id);
    }

    public function loadRepositories(int $github_app_id): void
    {
        $this->authorizeClusterCredentials();
        $this->repositories = $this->branches = collect();
        $this->selected_github_app_id = $github_app_id;
        $githubApp = $this->githubApp();
        $this->github_app_name = $githubApp->name;
        $this->github_app_installation_path = getInstallationPath($githubApp);
        try {
            $this->repositories = BrowseGitApp::make()->githubRepositories($githubApp)['repositories']->values();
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
        $this->selected_repository_owner = (string) data_get($repository, 'owner.login');
        $this->selected_repository_repo = (string) data_get($repository, 'name');
        $this->branches = collect();
        try {
            $this->branches = BrowseGitApp::make()->githubBranches($this->githubApp(), $this->selected_repository_owner, $this->selected_repository_repo);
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
        $this->validate(ClusterGitForm::githubRules());
        $githubApp = $this->githubApp();
        $repository = rtrim($githubApp->html_url, '/').'/'.$this->selected_repository_owner.'/'.$this->selected_repository_repo;

        return $this->createClusterGitApplication($repository, $this->selected_branch_name, $githubApp, 'selected_branch_name');
    }

    public function render()
    {
        return view('livewire.project.new.cluster-github-private-repository');
    }
}
