<?php

namespace App\Livewire\ImageScan;

use App\Services\ImageScan\FleetListing;
use App\Services\ImageScan\TeamVulnerabilities;
use App\Traits\ListensToTeamChannel;
use Illuminate\Contracts\View\View;
use Illuminate\Pagination\LengthAwarePaginator;
use Illuminate\Support\Collection;
use Livewire\Attributes\Url;
use Livewire\Component;
use Livewire\WithPagination;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * The team Security page (spec 15.8): the resources of the session team the user can see with their stored security
 * status, most urgent first, and a search by vulnerability ID or package across their current scans. No buttons and
 * no bulk actions: the Action column links to the Security card of each resource. Resources that were not scanned are
 * hidden until the user shows them (the line under the table counts them) or filters by "Not checked".
 */
class FleetVulnerabilities extends Component
{
    use ListensToTeamChannel;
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

    /** @var list<string> SecurityStatusType values. */
    #[Url(except: [])]
    public $statuses = [];

    /** Shows the resources that were not scanned when no status filter is set. */
    #[Url(except: false)]
    public bool $showNotChecked = false;

    public int $perPage = 25;

    /** At most one reload per this many seconds for scan events of other resources. */
    public const RELOAD_INTERVAL = 10;

    /** When a scan event last reloaded the page (Unix time). */
    public int $reloadedAt = 0;

    /** A scan result came in during the interval; the page reloads once the interval ends. */
    public bool $reloadPending = false;

    private ?TeamVulnerabilities $fleet = null;

    public function getListeners(): array
    {
        return $this->teamChannelListeners([
            'ImageScanUpdated' => 'scanUpdated',
        ]);
    }

    /**
     * A scan finished somewhere in the team: render again with the new results, at most once per RELOAD_INTERVAL
     * seconds, because a scan of a whole server sends one event per image. Progress updates of a running scan change no
     * result, so they do not reload the page.
     *
     * @param  array<string, mixed>  $event
     */
    public function scanUpdated(array $event = []): void
    {
        if (data_get($event, 'final', true) === false) {
            $this->skipRender();

            return;
        }

        $now = now()->getTimestamp();
        if ($now - $this->reloadedAt < self::RELOAD_INTERVAL) {
            $this->reloadPending = true;
            $this->skipRender();

            return;
        }

        $this->reloadedAt = $now;
        $this->reloadPending = false;
    }

    /**
     * Render the scan results that came in during the last interval.
     */
    public function reloadPendingResults(): void
    {
        if (! $this->reloadPending) {
            $this->skipRender();

            return;
        }

        $this->reloadedAt = now()->getTimestamp();
        $this->reloadPending = false;
    }

    public function toggleNotChecked(): void
    {
        $this->showNotChecked = ! $this->showNotChecked;
        $this->resetPage();
    }

    public function updated(string $property): void
    {
        $this->normalizeFilters();

        if (in_array($property, ['search', 'perPage'], true)) {
            $this->resetPage();
        }
    }

    /**
     * Keeps only string values, and only allowed statuses. Servers and projects are checked against the options in
     * render().
     */
    private function normalizeFilters(): void
    {
        ['servers' => $this->servers, 'projects' => $this->projects, 'statuses' => $this->statuses] = FleetListing::normalize($this->servers, $this->projects, $this->statuses);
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
        if (in_array($status, TeamVulnerabilities::STATUS_ORDER, true)) {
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

    /**
     * The list of the current filters. Server and project filters without an option are dropped, like before.
     */
    private function fleetListing(): FleetListing
    {
        $this->normalizeFilters();
        $listing = new FleetListing($this->fleet(currentTeam()->id), $this->search, $this->servers, $this->projects, $this->statuses, $this->showNotChecked);
        ['servers' => $this->servers, 'projects' => $this->projects] = $listing->listing();

        return $listing;
    }

    /**
     * The shown resources as a Markdown table for the clipboard.
     */
    public function copyList(string $format): string
    {
        abort_unless($format === 'markdown', 404);
        $this->skipRender();

        return $this->fleetListing()->markdown(currentTeam());
    }

    /**
     * Downloads the shown resources as CSV or JSON.
     */
    public function downloadList(string $format): StreamedResponse
    {
        abort_unless(in_array($format, ['csv', 'json'], true), 404);

        return $this->fleetListing()->download(currentTeam(), $format);
    }

    public function render(): View
    {
        $data = $this->fleetListing()->viewData(currentTeam());
        $rows = $data['rows'];
        unset($data['rows'], $data['servers'], $data['projects']);

        return view('livewire.image-scan.fleet-vulnerabilities', [
            'items' => $this->paginate($rows),
            ...$data,
        ]);
    }

    /**
     * "3 resources on 2 servers were not scanned, so Coolify cannot tell." Resources without a server leave out the
     * servers part when no server is left.
     */
    public static function notScannedSentence(int $resources, int $servers): string
    {
        return FleetListing::notScannedSentence($resources, $servers);
    }

    /**
     * The team's resources and their stored statuses, loaded once per request.
     */
    private function fleet(int $teamId): TeamVulnerabilities
    {
        if ($this->fleet?->teamId !== $teamId) {
            $this->fleet = TeamVulnerabilities::load($teamId);
        }

        return $this->fleet;
    }

    /**
     * update_now, update_available, no_fix, check_needed, ok, not_checked; then the resource name.
     *
     * @param  Collection<int, array<string, mixed>>  $entries
     * @return Collection<int, array<string, mixed>>
     */
    public static function byStatus(Collection $entries): Collection
    {
        return FleetListing::byStatus($entries);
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
