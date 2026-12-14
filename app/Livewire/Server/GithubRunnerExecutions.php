<?php

namespace App\Livewire\Server;

use App\Enums\GithubRunnerStatus;
use App\Jobs\CleanupGithubRunnerJob;
use App\Models\GithubRunnerExecution;
use App\Models\Server;
use Illuminate\Contracts\View\View;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Url;
use Livewire\Component;
use Livewire\WithPagination;

class GithubRunnerExecutions extends Component
{
    use AuthorizesRequests;
    use WithPagination;

    public const PAGE_NAME = 'runnersPage';

    /** @var array<string, array<int, GithubRunnerStatus>> */
    private const STATUS_FILTERS = [
        'active' => [GithubRunnerStatus::Queued, GithubRunnerStatus::Provisioning, GithubRunnerStatus::Idle, GithubRunnerStatus::Running],
        'completed' => [GithubRunnerStatus::Completed],
        'failed' => [GithubRunnerStatus::Failed, GithubRunnerStatus::TimedOut],
        'cancelled' => [GithubRunnerStatus::Cancelled],
    ];

    public Server $server;

    public string $search = '';

    public string $status = 'all';

    /** In the URL, so a reload of a later page keeps the page size that the page number refers to. */
    #[Url(as: 'runnersPerPage', except: 25)]
    public int $perPage = 25;

    public function mount(Server $server): void
    {
        $this->authorize('view', $server);
        $this->server = $server;
    }

    public function updatedSearch(): void
    {
        $this->resetPage(self::PAGE_NAME);
    }

    public function updatedStatus(): void
    {
        if ($this->status !== 'all' && ! array_key_exists($this->status, self::STATUS_FILTERS)) {
            $this->status = 'all';
        }
        $this->resetPage(self::PAGE_NAME);
    }

    public function updatedPerPage(): void
    {
        $this->perPage = max(1, min(100, $this->perPage));
        $this->resetPage(self::PAGE_NAME);
    }

    public function resetFilters(): void
    {
        $this->reset('search', 'status');
        $this->resetPage(self::PAGE_NAME);
    }

    public function cancel(int $executionId)
    {
        $this->authorize('update', $this->server);

        try {
            $execution = $this->query()->whereKey($executionId)->firstOrFail();
            if (! $execution->isActive()) {
                return;
            }
            $hadServer = $execution->server_id !== null;
            $execution->finish(GithubRunnerStatus::Cancelled, 'Cancelled by a user.');
            if ($hadServer) {
                CleanupGithubRunnerJob::dispatch($execution->id);
            }
            $this->dispatch('success', 'Runner cancelled.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render(): View
    {
        $this->perPage = max(1, min(100, $this->perPage));
        $executions = $this->filteredQuery()->paginate($this->perPage, pageName: self::PAGE_NAME);
        if ($executions->currentPage() > $executions->lastPage()) {
            $this->setPage($executions->lastPage(), self::PAGE_NAME);
            $executions = $this->filteredQuery()->paginate($this->perPage, pageName: self::PAGE_NAME);
        }

        $isFiltered = trim($this->search) !== '' || $this->status !== 'all';

        return view('livewire.server.github-runner-executions', [
            'executions' => $executions,
            'hasAnyRunner' => $isFiltered ? $this->query()->exists() : $executions->total() > 0,
        ]);
    }

    /**
     * Runners of this server, plus queued jobs of its GitHub App that wait for free capacity.
     */
    private function query(): Builder
    {
        $githubAppId = $this->server->githubRunnerConfig()->value('github_app_id');

        return GithubRunnerExecution::query()->where(function (Builder $query) use ($githubAppId) {
            $query->where('server_id', $this->server->id);
            if ($githubAppId) {
                $query->orWhere(fn (Builder $queued) => $queued
                    ->whereNull('server_id')
                    ->where('status', GithubRunnerStatus::Queued)
                    ->where('github_app_id', $githubAppId));
            }
        });
    }

    private function filteredQuery(): Builder
    {
        $search = trim($this->search);
        $pattern = '%'.addcslashes(mb_strtolower($search), '%_\\').'%';
        $statuses = self::STATUS_FILTERS[$this->status] ?? null;

        return $this->query()
            ->when($statuses, fn (Builder $query) => $query->whereIn('status', $statuses))
            ->when($search !== '', fn (Builder $query) => $query->where(fn (Builder $query) => $query
                ->whereRaw("LOWER(repository_full_name) LIKE ? ESCAPE '\\'", [$pattern])
                ->orWhereRaw("LOWER(workflow_name) LIKE ? ESCAPE '\\'", [$pattern])
                ->orWhereRaw("LOWER(job_name) LIKE ? ESCAPE '\\'", [$pattern])))
            ->latest('id');
    }
}
