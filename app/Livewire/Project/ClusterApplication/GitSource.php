<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\Build\IssueNodeGitCredential;
use App\Actions\Node\UpdateNodeWorkloadSettings;
use App\Livewire\Project\Shared\ConfigurationChecker;
use App\Models\GithubApp;
use App\Models\NodeWorkload;
use App\Models\PrivateKey;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Throwable;

/**
 * The Git Source page of a Git cluster application, like the v4 Source page: the repository, the
 * branch, an optional commit to build, and the credential (public, a GitHub App, or a deploy key
 * of the workload's team). A preview and a stack service use the source of their parent, so the
 * page shows it read-only.
 */
class GitSource extends Component
{
    use AuthorizesRequests;

    private const SOURCE_KINDS = ['public', 'github-app', 'deploy-key'];

    #[Locked]
    public NodeWorkload $workload;

    public string $gitRepository = '';

    public string $gitBranch = '';

    public string $gitCommitSha = '';

    /** One of SOURCE_KINDS. */
    public string $sourceKind = 'public';

    public ?int $githubAppId = null;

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
            if (! in_array($this->sourceKind, self::SOURCE_KINDS, true)) {
                throw ValidationException::withMessages(['sourceKind' => 'Choose a source.']);
            }
            UpdateNodeWorkloadSettings::make()->gitSource($this->workload, [
                'git_repository' => $this->gitRepository,
                'git_branch' => $this->gitBranch,
                'git_commit_sha' => $this->gitCommitSha,
                'github_app_id' => $this->sourceKind === 'github-app' ? $this->githubAppId : null,
                'private_key_id' => $this->sourceKind === 'deploy-key' ? $this->privateKeyId : null,
            ], auth()->user());
        } catch (ValidationException $exception) {
            $fields = ['git_repository' => 'gitRepository', 'git_branch' => 'gitBranch', 'git_commit_sha' => 'gitCommitSha', 'github_app_id' => 'githubAppId', 'private_key_id' => 'privateKeyId'];
            foreach ($exception->errors() as $key => $messages) {
                $this->addError($fields[$key] ?? $key, $messages[0]);
            }

            return;
        } catch (Throwable $exception) {
            handleError($exception, $this);

            return;
        }
        $this->workload->refresh();
        $this->fillFromWorkload();
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('success', 'Git source saved. Deploy to build it.');
    }

    public function render(): View
    {
        return view('livewire.project.cluster-application.git-source', [
            'ownsSource' => $this->workload->canHavePreviews(),
            ...$this->credentialOptions(),
        ]);
    }

    private function fillFromWorkload(): void
    {
        $this->gitRepository = (string) $this->workload->git_repository;
        $this->gitBranch = (string) $this->workload->git_branch;
        $this->gitCommitSha = (string) $this->workload->git_commit_sha;
        $this->githubAppId = $this->workload->github_app_id;
        $this->privateKeyId = $this->workload->private_key_id;
        $this->sourceKind = match (true) {
            $this->githubAppId !== null => 'github-app',
            $this->privateKeyId !== null => 'deploy-key',
            default => 'public',
        };
    }

    /**
     * The GitHub Apps and deploy keys of the workload's team. A user without `useTeamCredentials`
     * sees only the credential that the application uses now, like the v4 Source page.
     *
     * @return array{githubAppOptions: list<array{value: int, label: string}>, privateKeyOptions: list<array{value: int, label: string}>}
     */
    private function credentialOptions(): array
    {
        $teamId = (int) $this->workload->team_id;
        $mayUseTeamCredentials = Gate::allows('useTeamCredentials', $this->workload);
        $githubApps = IssueNodeGitCredential::githubApps($teamId)
            ->when(! $mayUseTeamCredentials, fn ($query) => $query->whereKey($this->workload->github_app_id ?? 0))
            ->orderBy('name')->get();
        $privateKeys = IssueNodeGitCredential::privateKeys($teamId)
            ->when(! $mayUseTeamCredentials, fn ($query) => $query->whereKey($this->workload->private_key_id ?? -1))
            ->orderBy('name')->get();

        return [
            'githubAppOptions' => $githubApps->map(fn (GithubApp $app): array => ['value' => $app->id, 'label' => $app->name])->values()->all(),
            'privateKeyOptions' => $privateKeys->map(fn (PrivateKey $key): array => ['value' => $key->id, 'label' => $key->name])->values()->all(),
        ];
    }
}
