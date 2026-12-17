<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\Build\CreateClusterGitWorkload;
use App\Actions\Node\UpdateNodeWorkloadSettings;
use App\Enums\NodeGitSourceKind;
use App\Livewire\Project\Shared\ConfigurationChecker;
use App\Models\NodeWorkload;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Gate;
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

    /** The property of the selected source of each kind. */
    private const SOURCE_ID_PROPERTIES = [
        'github-app' => 'githubAppId',
        'gitlab-app' => 'gitlabAppId',
        'gitea-app' => 'giteaAppId',
        'deploy-key' => 'privateKeyId',
    ];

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
            $kind = NodeGitSourceKind::tryFrom($this->sourceKind);
            if ($kind === null && $this->sourceKind !== 'public') {
                throw ValidationException::withMessages(['sourceKind' => 'Choose a source.']);
            }
            UpdateNodeWorkloadSettings::make()->gitSource($this->workload, [
                'git_repository' => $this->gitRepository,
                'git_branch' => $this->gitBranch,
                'git_commit_sha' => $this->gitCommitSha,
                'source_kind' => $kind?->value,
                'source_id' => $kind === null ? null : $this->{self::SOURCE_ID_PROPERTIES[$kind->value]},
            ], auth()->user());
        } catch (ValidationException $exception) {
            $fields = ['git_repository' => 'gitRepository', 'git_branch' => 'gitBranch', 'git_commit_sha' => 'gitCommitSha', 'source_kind' => 'sourceKind', 'source_id' => self::SOURCE_ID_PROPERTIES[$this->sourceKind] ?? 'sourceKind'];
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
            'sourceIdProperties' => self::SOURCE_ID_PROPERTIES,
            'sourceOptions' => $this->sourceOptions(),
        ]);
    }

    private function fillFromWorkload(): void
    {
        $this->gitRepository = (string) $this->workload->git_repository;
        $this->gitBranch = (string) $this->workload->git_branch;
        $this->gitCommitSha = (string) $this->workload->git_commit_sha;
        foreach (NodeGitSourceKind::cases() as $kind) {
            $this->{self::SOURCE_ID_PROPERTIES[$kind->value]} = $this->workload->{$kind->column()};
        }
        $this->sourceKind = NodeGitSourceKind::of($this->workload)?->value ?? 'public';
    }

    /**
     * The sources of each kind of the workload's team. A user without `useTeamCredentials` sees
     * only the credential that the application uses now, like the v4 Source page.
     *
     * @return array<string, list<array{value: int, label: string}>>
     */
    private function sourceOptions(): array
    {
        $teamId = (int) $this->workload->team_id;
        $mayUseTeamCredentials = Gate::allows('useTeamCredentials', $this->workload);
        $options = [];
        foreach (NodeGitSourceKind::cases() as $kind) {
            $options[$kind->value] = $kind->query($teamId)
                ->when(! $mayUseTeamCredentials, fn ($query) => $query->whereKey($this->workload->{$kind->column()} ?? -1))
                ->orderBy('name')
                ->get()
                // A cluster build reads a token source over https://, so an http:// source is left out unless it is the current one.
                ->filter(fn ($source): bool => ! $kind->usesToken()
                    || CreateClusterGitWorkload::sourceUsesHttps($source)
                    || $source->id === $this->workload->{$kind->column()})
                ->map(fn ($source): array => ['value' => $source->id, 'label' => $source->name])
                ->values()
                ->all();
        }

        return $options;
    }
}
