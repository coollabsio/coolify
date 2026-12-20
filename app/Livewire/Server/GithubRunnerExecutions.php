<?php

namespace App\Livewire\Server;

use App\Actions\Server\GithubRunners\CancelGithubRunnerExecution;
use App\Actions\Server\GithubRunners\ListGithubRunnerExecutions;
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
        $this->status = ListGithubRunnerExecutions::status($this->status);
        $this->resetPage(self::PAGE_NAME);
    }

    public function updatedPerPage(): void
    {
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
            if (! CancelGithubRunnerExecution::run($this->server, $executionId)) {
                return;
            }
            $this->dispatch('success', 'Runner cancelled.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render(): View
    {
        $this->perPage = ListGithubRunnerExecutions::perPage($this->perPage);
        $executions = $this->filteredQuery()->paginate($this->perPage, pageName: self::PAGE_NAME);
        if ($executions->currentPage() > $executions->lastPage()) {
            $this->setPage($executions->lastPage(), self::PAGE_NAME);
            $executions = $this->filteredQuery()->paginate($this->perPage, pageName: self::PAGE_NAME);
        }

        $isFiltered = ListGithubRunnerExecutions::isFiltered($this->search, $this->status);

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
        return CancelGithubRunnerExecution::query($this->server);
    }

    private function filteredQuery(): Builder
    {
        return ListGithubRunnerExecutions::query($this->server, $this->search, $this->status);
    }
}
