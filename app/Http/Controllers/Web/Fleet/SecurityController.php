<?php

namespace App\Http\Controllers\Web\Fleet;

use App\Enums\SecurityFindingSeverity;
use App\Http\Controllers\Controller;
use App\Services\Dashboard\DashboardTabs;
use App\Services\Dashboard\TeamData;
use App\Services\Security\SecurityListing;
use App\Services\Security\TeamSecurity;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the dashboard Security tab (Livewire\Fleet\Security): the security findings of the
 * servers, resources, and the session team, most severe first. Like the Livewire page, only admins and owners with
 * access to the whole team open it (route middleware access.team-wide and the role check here, on every request).
 * It reads only; the list state (search, filters, page) is in the query, like the #[Url] properties of the component.
 */
class SecurityController extends Controller
{
    public function show(Request $request): Response
    {
        $this->authorizeAdmin($request);

        return Inertia::render('Fleet/Security', [
            'title' => 'Security | Coolify',
            'dashboardTabs' => DashboardTabs::for($request->user(), currentTeam()),
            'listing' => $this->state($request),
            'urls' => ['data' => route('security.data', absolute: false)],
        ]);
    }

    public function data(Request $request): JsonResponse
    {
        $this->authorizeAdmin($request);

        return response()->json($this->state($request));
    }

    private function authorizeAdmin(Request $request): void
    {
        $team = currentTeam();
        abort_unless($team && $request->user()->isAdminOfTeam($team->id), 403);
    }

    /**
     * The render() data of the Livewire component with one page of findings.
     *
     * @return array<string, mixed>
     */
    private function state(Request $request): array
    {
        $listing = new SecurityListing(
            app(TeamData::class)->security(currentTeam()),
            $request->query('search', ''),
            $request->query('severities', []),
            $request->query('categories', []),
        );
        $rows = $listing->shown;
        $counts = $listing->severityCounts();

        $perPage = max(1, min(100, $request->integer('perPage', 25) ?: 25));
        $lastPage = max(1, (int) ceil($rows->count() / $perPage));
        $page = max(1, min($request->integer('page', 1), $lastPage));
        $pageRows = $rows->forPage($page, $perPage)->values();

        return [
            'state' => [
                'search' => $listing->search,
                'severities' => $listing->severities,
                'categories' => $listing->categories,
                'page' => $page,
                'perPage' => $perPage,
            ],
            'severityOptions' => array_map(fn (SecurityFindingSeverity $severity): array => [
                'value' => $severity->value,
                'label' => $severity->label(),
                'badgeType' => $severity->badgeType(),
                'count' => (int) ($counts[$severity->value] ?? 0),
            ], SecurityFindingSeverity::cases()),
            'categoryOptions' => collect(TeamSecurity::CATEGORIES)
                ->map(fn (string $label, string $value): array => ['value' => $value, 'label' => $label])->values()->all(),
            'hasFilters' => $listing->hasFilters(),
            'hasFindings' => $listing->hasFindings(),
            'pagination' => [
                'from' => $pageRows->isEmpty() ? 0 : ($page - 1) * $perPage + 1,
                'to' => $pageRows->isEmpty() ? 0 : ($page - 1) * $perPage + $pageRows->count(),
                'total' => $rows->count(),
                'currentPage' => $page,
                'lastPage' => $lastPage,
            ],
            'rows' => $pageRows->map(fn (array $finding): array => [
                'key' => $finding['key'],
                'severity' => $finding['severity']->value,
                'severityLabel' => $finding['severity']->label(),
                'badgeType' => $finding['severity']->badgeType(),
                'title' => $finding['title'],
                'detail' => $finding['detail'],
                'subject' => $finding['subject'],
                'subjectUrl' => self::relative($finding['subjectUrl']),
                'category' => TeamSecurity::CATEGORIES[$finding['category']],
                'actionLabel' => $finding['actionLabel'] ?? 'Open',
                'actionUrl' => self::relative($finding['actionUrl']),
            ])->all(),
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
