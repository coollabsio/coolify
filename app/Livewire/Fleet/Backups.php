<?php

namespace App\Livewire\Fleet;

use App\Enums\BackupCoverageStatus;
use App\Services\Backups\BackupsListing;
use App\Services\Dashboard\TeamData;
use Illuminate\Contracts\View\View;
use Illuminate\Pagination\LengthAwarePaginator;
use Illuminate\Support\Collection;
use Livewire\Attributes\Url;
use Livewire\Component;
use Livewire\WithPagination;

/**
 * The team Backups page: which databases and storages of the session team have backups, and whether those backups
 * work, most urgent first. Members limited to some projects see the resources they have access to.
 */
class Backups extends Component
{
    use WithPagination;

    #[Url(except: '')]
    public string $search = '';

    /**
     * Untyped, like $projects and $statuses: a malformed URL or request value (a string, nested arrays) must not fail
     * the page. `normalizeFilters()` keeps only known string values.
     *
     * @var list<string> Server UUIDs.
     */
    public $servers = [];

    /** @var list<string> Project UUIDs. */
    public $projects = [];

    /** @var list<string> BackupCoverageStatus values. */
    #[Url(except: [])]
    public $statuses = [];

    public int $perPage = 25;

    public function updated(string $property): void
    {
        $this->normalizeFilters();

        if (in_array($property, ['search', 'perPage'], true)) {
            $this->resetPage();
        }
    }

    /**
     * Keeps only string values, and only known statuses. Servers and projects are checked against the options in
     * render().
     */
    private function normalizeFilters(): void
    {
        ['servers' => $this->servers, 'projects' => $this->projects, 'statuses' => $this->statuses] = BackupsListing::normalize($this->servers, $this->projects, $this->statuses);
    }

    public function toggleServer(string $uuid): void
    {
        $this->servers = $this->toggle($this->servers, $uuid);
    }

    public function toggleProject(string $uuid): void
    {
        $this->projects = $this->toggle($this->projects, $uuid);
    }

    public function toggleStatus(string $status): void
    {
        if (BackupCoverageStatus::tryFrom($status) !== null) {
            $this->statuses = $this->toggle($this->statuses, $status);
        }
    }

    public function resetFilters(): void
    {
        $this->servers = [];
        $this->projects = [];
        $this->statuses = [];
        $this->resetPage();
    }

    /**
     * @param  list<string>  $values
     * @return list<string>
     */
    private function toggle(array $values, string $value): array
    {
        $this->resetPage();

        return in_array($value, $values, true)
            ? array_values(array_diff($values, [$value]))
            : [...$values, $value];
    }

    public function render(): View
    {
        $team = currentTeam();
        abort_if($team === null, 403);
        $this->normalizeFilters();
        $listing = new BackupsListing(app(TeamData::class)->backups($team->id), $this->search, $this->servers, $this->projects, $this->statuses);
        $this->servers = $listing->servers;
        $this->projects = $listing->projects;

        return view('livewire.fleet.backups', [
            'items' => $this->paginate($listing->shown),
            'statusCounts' => $listing->statusCounts(),
            'serverOptions' => $listing->serverOptions,
            'projectOptions' => $listing->projectOptions,
            'hasFilters' => $listing->hasFilters(),
            'hasResources' => $listing->hasResources(),
        ]);
    }

    /**
     * @param  Collection<int, array<string, mixed>>  $rows
     */
    private function paginate(Collection $rows): LengthAwarePaginator
    {
        $this->perPage = max(1, min(100, $this->perPage));
        $lastPage = max(1, (int) ceil($rows->count() / $this->perPage));
        $page = max(1, min((int) $this->getPage(), $lastPage));
        if ($page !== (int) $this->getPage()) {
            $this->setPage($page);
        }

        return new LengthAwarePaginator($rows->forPage($page, $this->perPage)->values(), $rows->count(), $this->perPage, $page);
    }
}
