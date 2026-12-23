<?php

namespace App\Services\ImageScan;

use App\Enums\SecurityStatusType;
use App\Models\Team;
use Illuminate\Support\Collection;
use Illuminate\Support\Str;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * The team Security page (spec 15.8) for one list state: the resources of the team with their stored security status,
 * most urgent first, or the search matches, with the server, project, and status filters. The logic of
 * Livewire\ImageScan\FleetVulnerabilities and of its Svelte version (Web\ImageScan\FleetVulnerabilitiesController).
 */
final class FleetListing
{
    /** @var list<string> */
    public readonly array $servers;

    /** @var list<string> */
    public readonly array $projects;

    /** @var list<string> */
    public readonly array $statuses;

    /** @var array<string, mixed>|null The listing, built once. */
    private ?array $listing = null;

    /**
     * @param  mixed  $servers  Server UUIDs; malformed values (a string, nested arrays) are dropped.
     * @param  mixed  $projects  Project UUIDs.
     * @param  mixed  $statuses  SecurityStatusType values.
     */
    public function __construct(
        public readonly TeamVulnerabilities $fleet,
        public readonly string $search,
        mixed $servers,
        mixed $projects,
        mixed $statuses,
        public readonly bool $showNotChecked,
    ) {
        $filters = self::normalize($servers, $projects, $statuses);
        $this->servers = $filters['servers'];
        $this->projects = $filters['projects'];
        $this->statuses = $filters['statuses'];
    }

    /**
     * Keeps only string values, and only allowed statuses. Servers and projects are checked against the options in
     * listing().
     *
     * @return array{servers: list<string>, projects: list<string>, statuses: list<string>}
     */
    public static function normalize(mixed $servers, mixed $projects, mixed $statuses): array
    {
        $strings = fn (mixed $values): array => array_values(array_unique(array_filter(is_array($values) ? $values : [], 'is_string')));

        return [
            'servers' => $strings($servers),
            'projects' => $strings($projects),
            'statuses' => array_values(array_intersect($strings($statuses), TeamVulnerabilities::STATUS_ORDER)),
        ];
    }

    /**
     * The resources in scope (server and project filters), the ones the table shows (status filter, or the search
     * matches) on all its pages, and the filter options. `servers` and `projects` are the filters that match an option.
     *
     * @return array{fleet: TeamVulnerabilities, inScope: Collection<int, array<string, mixed>>, notScanned: Collection<int, array<string, mixed>>, rows: Collection<int, array<string, mixed>>, searching: bool, serverOptions: array<string, string>, projectOptions: array<string, string>, servers: list<string>, projects: list<string>}
     */
    public function listing(): array
    {
        return $this->listing ??= $this->buildListing();
    }

    /**
     * @return array{fleet: TeamVulnerabilities, inScope: Collection<int, array<string, mixed>>, notScanned: Collection<int, array<string, mixed>>, rows: Collection<int, array<string, mixed>>, searching: bool, serverOptions: array<string, string>, projectOptions: array<string, string>, servers: list<string>, projects: list<string>}
     */
    private function buildListing(): array
    {
        $fleet = $this->fleet;
        $entries = $fleet->entries;

        $serverOptions = $entries->pluck('server')->filter()->unique('id')
            ->mapWithKeys(fn ($server) => [$server->uuid => $server->name])->sort(SORT_NATURAL | SORT_FLAG_CASE)->all();
        $projectOptions = $entries->pluck('project')->filter()->unique('id')
            ->mapWithKeys(fn ($project) => [$project->uuid => $project->name])->sort(SORT_NATURAL | SORT_FLAG_CASE)->all();
        $servers = array_values(array_intersect($this->servers, array_keys($serverOptions)));
        $projects = array_values(array_intersect($this->projects, array_keys($projectOptions)));

        $inScope = $entries->filter(fn (array $entry): bool => ($servers === [] || in_array($entry['server']?->uuid, $servers, true))
            && ($projects === [] || in_array($entry['project']?->uuid, $projects, true)))->values();
        $filtered = $inScope->filter(fn (array $entry): bool => $this->statuses === []
            ? $this->showNotChecked || $entry['security']->status !== SecurityStatusType::NotChecked
            : in_array($entry['security']->status->value, $this->statuses, true))->values();

        $searching = trim($this->search) !== '';
        $rows = $searching
            ? $fleet->search($filtered->filter(fn (array $entry): bool => $entry['scanned'])->values(), $this->search)
            : self::byStatus($filtered);

        return [
            'fleet' => $fleet,
            'inScope' => $inScope,
            'notScanned' => $inScope->filter(fn (array $entry): bool => $entry['security']->status === SecurityStatusType::NotChecked),
            'rows' => $rows,
            'searching' => $searching,
            'serverOptions' => $serverOptions,
            'projectOptions' => $projectOptions,
            'servers' => $servers,
            'projects' => $projects,
        ];
    }

    /**
     * The shown resources as a Markdown table for the clipboard.
     */
    public function markdown(Team $team): string
    {
        ['rows' => $rows, 'searching' => $searching] = $this->listing();
        $count = number_format($rows->count()).' '.str('resource')->plural($rows->count());
        $title = $searching
            ? 'Resources with '.trim($this->search)." ({$count})"
            : 'Security of '.$team->name." ({$count})";

        return FleetExport::markdown($title, FleetExport::entries($rows, $searching, TeamVulnerabilities::STATE_LABELS), $searching);
    }

    /**
     * Downloads the shown resources as CSV or JSON.
     */
    public function download(Team $team, string $format): StreamedResponse
    {
        ['rows' => $rows, 'searching' => $searching] = $this->listing();
        $entries = FleetExport::entries($rows, $searching, TeamVulnerabilities::STATE_LABELS);
        $content = $format === 'csv'
            ? FleetExport::csv($entries, $searching)
            : FleetExport::json(['team' => (string) $team->name, 'search' => $searching ? trim($this->search) : null], $entries);
        $name = (Str::slug((string) $team->name) ?: 'team').'-security-'.now()->toDateString().'.'.$format;

        return response()->streamDownload(function () use ($content): void {
            echo $content;
        }, $name, ['Content-Type' => $format === 'csv' ? 'text/csv; charset=UTF-8' : 'application/json']);
    }

    /**
     * The render() data of the Livewire component without the pagination: `rows` are the rows of all pages.
     *
     * @return array<string, mixed>
     */
    public function viewData(Team $team): array
    {
        $listing = $this->listing();
        $inScope = $listing['inScope'];
        $notScanned = $listing['notScanned'];
        $searching = $listing['searching'];
        $user = auth()->user();

        $statusCounts = $inScope->countBy(fn (array $entry): string => $entry['security']->status->value);
        $statusOptions = collect(TeamVulnerabilities::STATUS_ORDER)
            ->mapWithKeys(fn (string $status): array => [$status => ['label' => TeamVulnerabilities::statusLabel(SecurityStatusType::from($status)), 'count' => $statusCounts[$status] ?? 0]])
            ->all();

        $notScannedServers = $notScanned->pluck('server')->filter()->unique('id')->count();

        return [
            'rows' => $listing['rows'],
            'servers' => $listing['servers'],
            'projects' => $listing['projects'],
            'shownCount' => $listing['rows']->count(),
            'searching' => $searching,
            'notScannedLine' => $notScanned->isEmpty() ? null : self::notScannedSentence($notScanned->count(), $notScannedServers),
            // The toggle only matters while no status filter is set.
            'notCheckedToggle' => $notScanned->isEmpty() || $this->statuses !== [] || $searching ? null : ($this->showNotChecked ? 'Hide them' : 'Show them'),
            'hidesNotChecked' => $this->statuses === [] && ! $this->showNotChecked && $notScanned->isNotEmpty(),
            'searchCapped' => $searching && $this->fleet->searchWasCapped(),
            'serversNotScanning' => $user->isAdminOfTeam($team->id) ? TeamVulnerabilities::serversNotScanning($team->id) : 0,
            'serverOptions' => $listing['serverOptions'],
            'projectOptions' => $listing['projectOptions'],
            'statusOptions' => $statusOptions,
            'hasFilters' => $listing['servers'] !== [] || $listing['projects'] !== [] || $this->statuses !== [],
            'hasResources' => $this->fleet->entries->isNotEmpty(),
            'stateLabels' => TeamVulnerabilities::STATE_LABELS,
        ];
    }

    /**
     * "3 resources on 2 servers were not scanned, so Coolify cannot tell." Resources without a server leave out the
     * servers part when no server is left.
     */
    public static function notScannedSentence(int $resources, int $servers): string
    {
        $subject = $resources.' '.str('resource')->plural($resources);
        if ($servers > 0) {
            $subject .= ' on '.$servers.' '.str('server')->plural($servers);
        }

        return $subject.($resources === 1 ? ' was' : ' were').' not scanned, so Coolify cannot tell.';
    }

    /**
     * update_now, update_available, no_fix, check_needed, ok, not_checked; then the resource name.
     *
     * @param  Collection<int, array<string, mixed>>  $entries
     * @return Collection<int, array<string, mixed>>
     */
    public static function byStatus(Collection $entries): Collection
    {
        $rank = array_flip(TeamVulnerabilities::STATUS_ORDER);

        return $entries
            ->sort(fn (array $a, array $b): int => ($rank[$a['security']->status->value] <=> $rank[$b['security']->status->value])
                ?: strnatcasecmp((string) $a['resource']->name, (string) $b['resource']->name))
            ->values();
    }
}
