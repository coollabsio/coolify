<?php

namespace App\Livewire\Fleet;

use App\Enums\SecurityFindingSeverity;
use App\Services\Dashboard\TeamData;
use App\Services\Security\TeamSecurity;
use Illuminate\Contracts\View\View;
use Illuminate\Pagination\LengthAwarePaginator;
use Illuminate\Support\Collection;
use Livewire\Attributes\Url;
use Livewire\Component;
use Livewire\WithPagination;

/**
 * The team Security page: the security findings of the servers, resources, and the team itself, most severe first.
 * Only admins and owners of the session team may open it: the server findings are admin data (ServerPolicy::viewSecurity).
 */
class Security extends Component
{
    use WithPagination;

    #[Url(except: '')]
    public string $search = '';

    /**
     * Untyped, like in Backups: a malformed URL or request value must not fail the page. `normalizeFilters()` keeps
     * only known string values.
     *
     * @var list<string> SecurityFindingSeverity values.
     */
    #[Url(except: [])]
    public $severities = [];

    /** @var list<string> Keys of TeamSecurity::CATEGORIES. */
    #[Url(except: [])]
    public $categories = [];

    public int $perPage = 25;

    /**
     * Runs on every request, so a user who lost the admin role or switched teams in another tab sees no findings.
     */
    public function boot(): void
    {
        $team = currentTeam();
        abort_unless($team && auth()->user()->isAdminOfTeam($team->id), 403);
    }

    public function updated(string $property): void
    {
        $this->normalizeFilters();

        if (in_array($property, ['search', 'perPage'], true)) {
            $this->resetPage();
        }
    }

    private function normalizeFilters(): void
    {
        $strings = fn (mixed $values): array => array_values(array_unique(array_filter(is_array($values) ? $values : [], 'is_string')));

        $this->severities = array_values(array_intersect($strings($this->severities), array_column(SecurityFindingSeverity::cases(), 'value')));
        $this->categories = array_values(array_intersect($strings($this->categories), array_keys(TeamSecurity::CATEGORIES)));
    }

    public function toggleSeverity(string $severity): void
    {
        if (SecurityFindingSeverity::tryFrom($severity) !== null) {
            $this->severities = $this->toggle($this->severities, $severity);
        }
    }

    public function toggleCategory(string $category): void
    {
        if (array_key_exists($category, TeamSecurity::CATEGORIES)) {
            $this->categories = $this->toggle($this->categories, $category);
        }
    }

    public function resetFilters(): void
    {
        $this->severities = [];
        $this->categories = [];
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
        $this->normalizeFilters();
        $findings = app(TeamData::class)->security(currentTeam())->findings;

        // The chips count the findings of the category and search filters, so they say what a click shows.
        $search = mb_strtolower(trim($this->search));
        $inScope = $findings->filter(fn (array $finding): bool => ($this->categories === [] || in_array($finding['category'], $this->categories, true))
            && ($search === '' || str_contains(mb_strtolower($finding['title'].' '.$finding['detail'].' '.$finding['subject']), $search)))
            ->values();
        $shown = $this->severities === []
            ? $inScope
            : $inScope->filter(fn (array $finding): bool => in_array($finding['severity']->value, $this->severities, true))->values();

        return view('livewire.fleet.security', [
            'items' => $this->paginate($shown),
            'severityCounts' => $inScope->countBy(fn (array $finding): string => $finding['severity']->value),
            'hasFilters' => $this->severities !== [] || $this->categories !== [] || $search !== '',
            'hasFindings' => $findings->isNotEmpty(),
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
