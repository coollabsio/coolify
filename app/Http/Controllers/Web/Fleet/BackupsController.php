<?php

namespace App\Http\Controllers\Web\Fleet;

use App\Enums\BackupCoverageStatus;
use App\Http\Controllers\Controller;
use App\Models\Application;
use App\Models\Service;
use App\Services\Backups\BackupsListing;
use App\Services\Dashboard\DashboardTabs;
use App\Services\Dashboard\TeamData;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the dashboard Backups tab (Livewire\Fleet\Backups): which databases and storages of
 * the session team have backups, and whether those backups work, most urgent first. Like the Livewire page, every
 * member opens it; TeamBackups loads only the resources that the user can see. It reads only; the list state (search,
 * filters, page) is in the query.
 */
class BackupsController extends Controller
{
    public function show(Request $request): Response
    {
        return Inertia::render('Fleet/Backups', [
            'title' => 'Backups | Coolify',
            'dashboardTabs' => DashboardTabs::for($request->user(), currentTeam()),
            'listing' => $this->state($request),
            'urls' => ['data' => route('backups.data', absolute: false)],
        ]);
    }

    public function data(Request $request): JsonResponse
    {
        return response()->json($this->state($request));
    }

    /**
     * The render() data of the Livewire component with one page of rows.
     *
     * @return array<string, mixed>
     */
    private function state(Request $request): array
    {
        $team = currentTeam();
        abort_if($team === null, 403);
        $listing = new BackupsListing(
            app(TeamData::class)->backups($team->id),
            $request->query('search', ''),
            $request->query('servers', []),
            $request->query('projects', []),
            $request->query('statuses', []),
        );
        $rows = $listing->shown;
        $counts = $listing->statusCounts();

        $perPage = max(1, min(100, $request->integer('perPage', 25) ?: 25));
        $lastPage = max(1, (int) ceil($rows->count() / $perPage));
        $page = max(1, min($request->integer('page', 1), $lastPage));
        $pageRows = $rows->forPage($page, $perPage)->values();

        return [
            'state' => [
                'search' => $listing->search,
                'servers' => $listing->servers,
                'projects' => $listing->projects,
                'statuses' => $listing->statuses,
                'page' => $page,
                'perPage' => $perPage,
            ],
            'statusOptions' => array_map(fn (BackupCoverageStatus $status): array => [
                'value' => $status->value,
                'label' => $status->label(),
                'badgeType' => $status->badgeType(),
                'count' => (int) ($counts[$status->value] ?? 0),
            ], BackupCoverageStatus::cases()),
            'serverOptions' => self::options($listing->serverOptions),
            'projectOptions' => self::options($listing->projectOptions),
            'hasFilters' => $listing->hasFilters(),
            'hasResources' => $listing->hasResources(),
            'pagination' => [
                'from' => $pageRows->isEmpty() ? 0 : ($page - 1) * $perPage + 1,
                'to' => $pageRows->isEmpty() ? 0 : ($page - 1) * $perPage + $pageRows->count(),
                'total' => $rows->count(),
                'currentPage' => $page,
                'lastPage' => $lastPage,
            ],
            'rows' => $pageRows->map(fn (array $row): array => self::row($row))->all(),
        ];
    }

    /**
     * @param  array<string, string>  $options
     * @return list<array{value: string, label: string}>
     */
    private static function options(array $options): array
    {
        return collect($options)->map(fn (string $label, string|int $value): array => ['value' => (string) $value, 'label' => $label])->values()->all();
    }

    /**
     * One table row, with the values that the Blade row computes.
     *
     * @param  array<string, mixed>  $row
     * @return array<string, mixed>
     */
    private static function row(array $row): array
    {
        $resource = $row['resource'];
        $status = $row['status'];
        $lastSuccessAt = $row['lastSuccessAt'];

        return [
            'key' => (string) $row['key'],
            'name' => (string) $row['name'],
            'logo' => resource_logo($resource),
            'icon' => match (true) {
                $resource instanceof Application => 'browser-code',
                $resource instanceof Service => 'layers',
                default => 'database',
            },
            'url' => self::relative($row['url']),
            'place' => $row['typeLabel'].' · '.$row['project']?->name.' / '.$row['environment']?->name,
            'server' => $row['server']?->name,
            'statusLabel' => $status->label(),
            'badgeType' => $status->badgeType(),
            'notCovered' => $status === BackupCoverageStatus::NotCovered,
            'running' => $row['lastRunStatus'] === 'running',
            'lastSuccess' => $lastSuccessAt ? ['human' => $lastSuccessAt->diffForHumans(), 'title' => $lastSuccessAt->toDayDateTimeString()] : null,
            'schedules' => (int) $row['schedules'],
            'enabledSchedules' => (int) $row['enabledSchedules'],
            'destination' => $row['schedules'] === 0 ? '-' : ($row['s3'] ? 'S3' : 'Local'),
        ];
    }

    /** The path, query, and fragment of a URL of this instance, for an Inertia visit. */
    private static function relative(?string $url): ?string
    {
        if ($url === null || $url === '') {
            return null;
        }
        $path = parse_url($url, PHP_URL_PATH) ?: '/';
        $query = parse_url($url, PHP_URL_QUERY);
        $fragment = parse_url($url, PHP_URL_FRAGMENT);

        return $path.($query ? '?'.$query : '').($fragment ? '#'.$fragment : '');
    }
}
