<?php

namespace App\Livewire\Project\New;

use App\Actions\Node\Build\IssueNodeGitCredential;
use App\Models\PrivateKey;
use App\Support\ClusterGitForm;
use App\Traits\CreatesClusterGitApplication;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Livewire\Attributes\Locked;
use Livewire\Component;

/** The v4 "Private Repository (with Deploy Key)" page for a cluster target. */
class ClusterGithubPrivateRepositoryDeployKey extends Component
{
    use AuthorizesRequests, CreatesClusterGitApplication;

    public string $current_step = 'private_keys';

    public Collection $private_keys;

    #[Locked]
    public ?int $private_key_id = null;

    public string $repository_url = '';

    public string $branch = 'main';

    public function mount(): void
    {
        $this->mountClusterTarget();
        $this->private_keys = Gate::allows('useTeamCredentials')
            ? IssueNodeGitCredential::privateKeys($this->clusterProject()->team_id)->orderBy('name')->get()
            : collect();
    }

    /** The selected key, checked again against the project team on every request. */
    private function privateKey(): PrivateKey
    {
        return IssueNodeGitCredential::privateKeys($this->clusterProject()->team_id)->findOrFail($this->private_key_id);
    }

    public function setPrivateKey(int $private_key_id): void
    {
        $this->authorizeClusterCredentials();
        $this->private_key_id = $private_key_id;
        $this->privateKey();
        $this->current_step = 'repository';
    }

    public function submit()
    {
        $this->repository_url = trim($this->repository_url);
        $this->branch = trim($this->branch);
        $this->validate(ClusterGitForm::deployKeyRules(), [], ClusterGitForm::deployKeyAttributes());

        return $this->createClusterGitApplication(ClusterGitForm::sshUrl($this->repository_url), $this->branch, $this->privateKey(), 'repository_url');
    }

    public function render()
    {
        return view('livewire.project.new.cluster-github-private-repository-deploy-key');
    }
}
