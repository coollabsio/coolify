<?php

namespace App\Livewire\Fleet;

use App\Enums\BackupCoverageStatus;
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
        $strings = fn (mixed $values): array => array_values(array_unique(array_filter(is_array($values) ? $values : [], 'is_string')));

        $this->servers = $strings($this->servers);
        $this->projects = $strings($this->projects);
        $this->statuses = array_values(array_intersect($strings($this->statuses), array_column(BackupCoverageStatus::cases(), 'value')));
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
        $backups = app(TeamData::class)->backups($team->id);
        $rows = $backups->rows;

        $serverOptions = $rows->pluck('server')->filter()->unique('id')
            ->mapWithKeys(fn ($server) => [$server->uuid => $server->name])->sort(SORT_NATURAL | SORT_FLAG_CASE)->all();
        $projectOptions = $rows->pluck('project')->filter()->unique('id')
            ->mapWithKeys(fn ($project) => [$project->uuid => $project->name])->sort(SORT_NATURAL | SORT_FLAG_CASE)->all();
        $this->servers = array_values(array_intersect($this->servers, array_keys($serverOptions)));
        $this->projects = array_values(array_intersect($this->projects, array_keys($projectOptions)));

        // The chips count the rows of the server, project, and search filters, so they say what a click shows.
        $search = mb_strtolower(trim($this->search));
        $inScope = $rows->filter(fn (array $row): bool => ($this->servers === [] || in_array($row['server']?->uuid, $this->servers, true))
            && ($this->projects === [] || in_array($row['project']?->uuid, $this->projects, true))
            && ($search === '' || str_contains(mb_strtolower($row['name'].' '.$row['typeLabel'].' '.$row['project']?->name.' '.$row['server']?->name), $search)))
            ->values();
        $shown = $this->statuses === []
            ? $inScope
            : $inScope->filter(fn (array $row): bool => in_array($row['status']->value, $this->statuses, true))->values();
        $statusCounts = $inScope->countBy(fn (array $row): string => $row['status']->value);

        return view('livewire.fleet.backups', [
            'items' => $this->paginate($shown),
            'statusCounts' => $statusCounts,
            'serverOptions' => $serverOptions,
            'projectOptions' => $projectOptions,
            'hasFilters' => $this->servers !== [] || $this->projects !== [] || $this->statuses !== [] || $search !== '',
            'hasResources' => $rows->isNotEmpty(),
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
