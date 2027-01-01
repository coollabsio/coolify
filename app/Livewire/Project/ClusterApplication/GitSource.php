<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Livewire\Project\Shared\ConfigurationChecker;
use App\Models\NodeWorkload;
use App\Support\ClusterGitSource;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Throwable;

/**
 * The Git Source page of a Git cluster application, like the v4 Source page: the repository, the
 * branch, an optional commit to build, and the credential (public, or a GitHub App, GitLab or Gitea
 * source, or deploy key of the workload's team). A preview and a stack service use the source of
 * their parent, so the page shows it read-only.
 */
class GitSource extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    public string $gitRepository = '';

    public string $gitBranch = '';

    public string $gitCommitSha = '';

    /** `public` or a NodeGitSourceKind value. */
    public string $sourceKind = 'public';

    public ?int $githubAppId = null;

    public ?int $gitlabAppId = null;

    public ?int $giteaAppId = null;

    public ?int $privateKeyId = null;

    public function mount(NodeWorkload $workload): void
    {
        $this->authorize('view', $workload);
        abort_unless($workload->buildsFromGit(), 404);
        $this->workload = $workload;
        $this->fillFromWorkload();
    }

    public function submit(): void
    {
        $this->resetErrorBag();
        try {
            $this->authorize('update', $this->workload);
            ClusterGitSource::save($this->workload, [
                'gitRepository' => $this->gitRepository,
                'gitBranch' => $this->gitBranch,
                'gitCommitSha' => $this->gitCommitSha,
                'sourceKind' => $this->sourceKind,
                ...collect(ClusterGitSource::SOURCE_ID_FIELDS)->mapWithKeys(fn (string $field): array => [$field => $this->{$field}])->all(),
            ], auth()->user());
        } catch (ValidationException $exception) {
            foreach ($exception->errors() as $key => $messages) {
                $this->addError($key, $messages[0]);
            }

            return;
        } catch (Throwable $exception) {
            handleError($exception, $this);

            return;
        }
        $this->workload->refresh();
        $this->fillFromWorkload();
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('success', ClusterGitSource::SAVED_MESSAGE);
    }

    public function render(): View
    {
        return view('livewire.project.cluster-application.git-source', [
            'ownsSource' => $this->workload->canHavePreviews(),
            'sourceIdProperties' => ClusterGitSource::SOURCE_ID_FIELDS,
            'sourceOptions' => ClusterGitSource::sourceOptions($this->workload),
        ]);
    }

    private function fillFromWorkload(): void
    {
        $this->fill(ClusterGitSource::form($this->workload));
    }
}
