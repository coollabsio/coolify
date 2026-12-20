<?php

namespace App\Http\Controllers\Web\ImageScan;

use App\Enums\SecurityStatusType;
use App\Http\Controllers\Controller;
use App\Models\Application;
use App\Models\Service;
use App\Services\Dashboard\DashboardTabs;
use App\Services\ImageScan\FleetListing;
use App\Services\ImageScan\TeamVulnerabilities;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * The Svelte (Inertia) version of the Vulnerabilities tab of the dashboard (Livewire\ImageScan\FleetVulnerabilities): the resources of
 * the session team that the user can see (TeamVulnerabilities applies the access grants), with their stored security
 * status. Like the Livewire component, it reads only and has no route parameter; the list state (search, filters,
 * page) is in the query, like the #[Url] properties of the component.
 */
class FleetVulnerabilitiesController extends Controller
{
    public function show(Request $request): Response
    {
        return Inertia::render('Fleet/Vulnerabilities', [
            'title' => 'Vulnerabilities | Coolify',
            'dashboardTabs' => DashboardTabs::for($request->user(), currentTeam()),
            'fleet' => $this->state($request),
            'teamId' => currentTeam()->id,
            'urls' => [
                'data' => route('vulnerabilities.data', absolute: false),
                'export' => route('vulnerabilities.export', absolute: false),
                'servers' => route('server.index', absolute: false),
            ],
        ]);
    }

    public function data(Request $request): JsonResponse
    {
        return response()->json($this->state($request));
    }

    /** copyList('markdown') as JSON {text}, and downloadList('csv'|'json'). */
    public function export(Request $request): JsonResponse|StreamedResponse
    {
        $format = (string) $request->query('format');
        abort_unless(in_array($format, ['markdown', 'csv', 'json'], true), 404);
        $listing = $this->listing($request);

        return $format === 'markdown'
            ? response()->json(['text' => $listing->markdown(currentTeam())])
            : $listing->download(currentTeam(), $format);
    }

    private function listing(Request $request): FleetListing
    {
        $search = $request->query('search');

        return new FleetListing(
            TeamVulnerabilities::load(currentTeam()->id),
            is_string($search) ? $search : '',
            $request->query('servers', []),
            $request->query('projects', []),
            $request->query('statuses', []),
            $request->boolean('showNotChecked'),
        );
    }

    /**
     * The render() data of the Livewire component with one page of rows.
     *
     * @return array<string, mixed>
     */
    private function state(Request $request): array
    {
        $listing = $this->listing($request);
        $data = $listing->viewData(currentTeam());
        $rows = $data['rows'];
        $searching = $data['searching'];

        $perPage = max(1, min(100, $request->integer('perPage', 25) ?: 25));
        $lastPage = max(1, (int) ceil($rows->count() / $perPage));
        $page = max(1, min($request->integer('page', 1), $lastPage));
        $pageRows = $rows->forPage($page, $perPage)->values();

        return [
            'state' => [
                'search' => $listing->search,
                'servers' => $data['servers'],
                'projects' => $data['projects'],
                'statuses' => $listing->statuses,
                'showNotChecked' => $listing->showNotChecked,
                'page' => $page,
                'perPage' => $perPage,
            ],
            'shownCount' => $data['shownCount'],
            'searching' => $searching,
            'notScannedLine' => $data['notScannedLine'],
            'notCheckedToggle' => $data['notCheckedToggle'],
            'hidesNotChecked' => $data['hidesNotChecked'],
            'searchCapped' => $data['searchCapped'],
            'maxDecodedScans' => TeamVulnerabilities::MAX_DECODED_SCANS,
            'serversNotScanning' => $data['serversNotScanning'],
            'serverOptions' => self::options($data['serverOptions']),
            'projectOptions' => self::options($data['projectOptions']),
            'statusOptions' => collect($data['statusOptions'])->map(fn (array $option, string $value): array => ['value' => $value, 'label' => $option['label'], 'count' => $option['count']])->values()->all(),
            'hasFilters' => $data['hasFilters'],
            'hasResources' => $data['hasResources'],
            'pagination' => [
                'from' => $pageRows->isEmpty() ? 0 : ($page - 1) * $perPage + 1,
                'to' => $pageRows->isEmpty() ? 0 : ($page - 1) * $perPage + $pageRows->count(),
                'total' => $rows->count(),
                'currentPage' => $page,
                'lastPage' => $lastPage,
            ],
            'rows' => $pageRows->map(fn (array $entry): array => $this->row($entry, $searching, $data['stateLabels']))->all(),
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
     * @param  array<string, mixed>  $entry
     * @param  array<string, string>  $stateLabels
     * @return array<string, mixed>
     */
    private function row(array $entry, bool $searching, array $stateLabels): array
    {
        $resource = $entry['resource'];
        $security = $entry['security'];
        $status = $security->status;
        $checkedAt = $security->checkedAt ?? $entry['scans']->max('scanned_at');
        $action = $searching ? null : TeamVulnerabilities::action($security);
        $match = $searching ? $entry['match'] : null;

        return [
            'key' => (string) $entry['key'],
            'name' => (string) $resource->name,
            'logo' => resource_logo($resource),
            'icon' => match (true) {
                $resource instanceof Application => 'browser-code',
                $resource instanceof Service => 'layers',
                default => 'database',
            },
            'link' => self::relative($entry['link']),
            'place' => $entry['project']?->name.' / '.$entry['environment']?->name,
            'statusLabel' => TeamVulnerabilities::statusLabel($status),
            'badgeType' => match ($status) {
                SecurityStatusType::UpdateNow => 'error',
                SecurityStatusType::UpdateAvailable => 'warning',
                SecurityStatusType::NoFix, SecurityStatusType::CheckNeeded => 'neutral',
                default => null,
            },
            'imagesLine' => $searching ? null : TeamVulnerabilities::imagesLine($security, $entry['images']),
            'action' => $action,
            'match' => $match === null ? null : [
                'severity' => (string) $match['severity'],
                'id' => (string) $match['id'],
                'package' => (string) $match['package'],
                'version' => (string) $match['version'],
                'more' => (int) $match['more'],
                'stateLabel' => $stateLabels[$match['state']] ?? '',
                'fixedIn' => $match['state'] === 'fixed' && filled($match['fixedIn']) ? (string) $match['fixedIn'] : null,
            ],
            'server' => $entry['server']?->name,
            'checkedAt' => $checkedAt ? ['human' => $checkedAt->diffForHumans(), 'title' => $checkedAt->toDayDateTimeString()] : null,
        ];
    }

    private static function relative(?string $url): ?string
    {
        if ($url === null || $url === '') {
            return null;
        }
        $path = parse_url($url, PHP_URL_PATH) ?: '/';
        $query = parse_url($url, PHP_URL_QUERY);

        return $path.($query ? '?'.$query : '');
    }
}
