<?php

namespace App\Http\Controllers\Web\Dashboard;

use App\Actions\Dashboard\LoadDashboard;
use App\Actions\Dashboard\LoadDashboardDeployments;
use App\Actions\Dashboard\LoadDashboardTraffic;
use App\Http\Controllers\Controller;
use App\Livewire\Concerns\RemembersCanvasView;
use App\Livewire\Dashboard;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\TeamInvitation;
use App\Services\Access\AccessResolver;
use App\Services\ImageScan\TeamVulnerabilities;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;
use Inertia\Response;
use Symfony\Component\HttpFoundation\Response as SymfonyResponse;

/**
 * The Svelte (Inertia) version of the dashboard (Livewire\Dashboard) with its deployments
 * (Livewire\Dashboard\ActiveDeployments) and traffic analytics (Livewire\Dashboard\TrafficAnalytics).
 */
class DashboardController extends Controller
{
    use RemembersCanvasView;

    private const PROJECT_SORTS = ['name-asc', 'name-desc', 'resources-asc', 'resources-desc', 'description-asc', 'description-desc'];

    private const SERVER_SORTS = ['name-asc', 'name-desc', 'description-asc', 'description-desc', 'status-asc', 'status-desc'];

    public function show(Request $request): Response|SymfonyResponse
    {
        $user = $request->user();
        $team = currentTeam();
        $showsTeamSections = app(AccessResolver::class)->coversWholeTeam($user, $team->id);

        // Like Livewire\Dashboard::mount(). An Inertia visit gets a 409 with the location, so the browser loads
        // the Livewire canvas in full.
        if ($showsTeamSections && $this->prefersCanvasView('dashboard')) {
            return Inertia::location(route('dashboard.canvas'));
        }

        if (session('error')) {
            Inertia::flash('toast', ['type' => 'error', 'title' => 'Error', 'description' => e((string) session('error'))]);
        }

        $dashboard = LoadDashboard::make();
        $projects = $dashboard->projects();
        $servers = $showsTeamSections ? Server::ownedByCurrentTeamCached() : collect();
        $statuses = $servers->mapWithKeys(fn (Server $server): array => [$server->id => LoadDashboard::serverStatus($server)]);
        $canCreate = Gate::allows('createAnyResource');

        return Inertia::render('Dashboard/Index', [
            'title' => 'Dashboard | Coolify',
            'invitations' => $dashboard->pendingInvitations($user)->map(fn (TeamInvitation $invitation): array => [
                'uuid' => $invitation->uuid,
                'teamName' => $invitation->team->name,
                'role' => ucfirst($invitation->role),
                'url' => route('team.invitation.show', $invitation->uuid, absolute: false),
            ])->values(),
            'security' => [
                'resources' => TeamVulnerabilities::updateNowResources($team->id),
                'storageKey' => 'coolify.image-scan.dashboard-update-now-dismissed.'.$team->id,
                'reviewUrl' => route('vulnerabilities', ['statuses' => ['update_now']], absolute: false),
            ],
            'starred' => $dashboard->starredResources($user, $team->id, $showsTeamSections)->map(fn (array $starred): array => [
                'starId' => $starred['star_id'],
                'name' => $starred['name'],
                'context' => $starred['context'],
                'href' => $starred['href'],
                'isServer' => $starred['resource'] instanceof Server,
                'logo' => $starred['resource'] instanceof Server ? null : resource_logo($starred['resource']),
                'icon' => match (true) {
                    $starred['resource'] instanceof Server => 'servers',
                    $starred['resource'] instanceof Application => 'browser-code',
                    $starred['resource'] instanceof Service => 'layers',
                    default => 'database',
                },
            ])->values(),
            'showsTeamSections' => $showsTeamSections,
            'canCreate' => $canCreate,
            'canCreatePrivateKey' => Gate::allows('create', PrivateKey::class),
            'projects' => $projects->map(fn (Project $project): array => $this->projectItem($project, $canCreate))->values(),
            'projectOrders' => $this->orders(self::PROJECT_SORTS, fn (string $sort): Collection => LoadDashboard::sortProjects($projects, $sort)),
            'projectViewMode' => $this->listView('dashboard_projects', 'table'),
            'servers' => $servers->map(fn (Server $server): array => [
                'uuid' => $server->uuid,
                'name' => $server->name,
                'description' => $server->description,
                'href' => route('server.show', ['server_uuid' => $server->uuid], absolute: false),
                'status' => $statuses[$server->id][0],
                'statusType' => $statuses[$server->id][1],
                'metricsUrl' => $server->isMetricsEnabled() ? route('server.dashboard-metrics', ['uuid' => $server->uuid], absolute: false) : null,
            ])->values(),
            'serverOrders' => $this->orders(self::SERVER_SORTS, fn (string $sort): Collection => LoadDashboard::sortServers($servers, $sort, fn (Server $server): string => $statuses[$server->id][0])),
            'serverViewMode' => $this->listView('dashboard_servers', 'table'),
            'hasPrivateKeys' => $showsTeamSections && PrivateKey::ownedByCurrentTeamCached()->isNotEmpty(),
            'hasTrafficAnalytics' => $servers->contains(fn (Server $server): bool => $server->isTrafficAnalyticsEnabled()),
            'itemLimit' => Dashboard::ITEM_LIMIT,
            // Polled every 3 s with a partial reload (Livewire: wire:poll.3000ms of ActiveDeployments).
            'deployments' => fn (): array => $this->deployments(),
            'urls' => [
                'projects' => route('project.index', absolute: false),
                'servers' => route('server.index', absolute: false),
                'dashboard' => route('dashboard', absolute: false),
                'canvas' => route('dashboard.canvas', absolute: false),
                'createProject' => route('project.index.store', absolute: false),
                'createServer' => route('server.create', absolute: false),
                'privateKeys' => route('security.private-key.index', absolute: false),
                'analytics' => route('analytics', absolute: false),
                'traffic' => route('dashboard.traffic', absolute: false),
                'unstar' => route('dashboard.stars.destroy', ['star' => '__star__'], absolute: false),
                'reorderStars' => route('dashboard.stars.reorder', absolute: false),
                'saveProjectView' => route('shell.list-view', ['page' => 'dashboard_projects'], absolute: false),
                'saveServerView' => route('shell.list-view', ['page' => 'dashboard_servers'], absolute: false),
            ],
        ]);
    }

    /**
     * Livewire: Dashboard::unstar(). Only a star of the user.
     */
    public function unstar(Request $request, int $star): JsonResponse
    {
        LoadDashboard::make()->unstar($request->user(), $star);

        return response()->json(['ok' => true]);
    }

    /**
     * Livewire: Dashboard::reorderStars(). Stars of other users are not found.
     */
    public function reorderStars(Request $request): JsonResponse
    {
        $validated = $request->validate([
            'starIds' => ['present', 'array', 'max:1000'],
            'starIds.*' => ['integer'],
        ]);
        LoadDashboard::make()->reorderStars($request->user(), array_map('intval', $validated['starIds']));

        return response()->json(['ok' => true]);
    }

    /**
     * Livewire: TrafficAnalytics::loadData() for a range (24h, 7d, 30d). The servers of the team with traffic
     * analytics, each authorized with viewTrafficAnalytics.
     */
    public function traffic(Request $request): JsonResponse
    {
        $range = in_array($request->query('range'), LoadDashboardTraffic::RANGES, true) ? (string) $request->query('range') : '24h';
        $servers = Server::ownedByCurrentTeamCached()
            ->filter(fn (Server $server) => $server->isTrafficAnalyticsEnabled())
            ->values();
        foreach ($servers as $server) {
            $this->authorize('viewTrafficAnalytics', $server);
        }

        $result = LoadDashboardTraffic::run($servers, $range);
        $overview = $result['overview'];
        $series = $result['series'];
        $requests = (int) ($overview['requests'] ?? 0);
        $errors = (int) ($overview['s4xx'] ?? 0) + (int) ($overview['s5xx'] ?? 0);

        return response()->json([
            'range' => $range,
            'serverCount' => $servers->count(),
            'overview' => $overview === null ? null : [
                'requests' => $requests,
                'requestsCompact' => compactNumber($requests),
                'requestsTitle' => number_format($requests).' requests',
                'uniqueVisitors' => compactNumber($overview['uniqueVisitors'] ?? 0),
                'uniqueVisitorsTitle' => number_format($overview['uniqueVisitors'] ?? 0).' unique visitors',
                'bandwidth' => formatBytes((int) ($overview['bytesIn'] ?? 0) + (int) ($overview['bytesOut'] ?? 0)),
                'errorRate' => $requests === 0 ? 0.0 : round(($errors / $requests) * 100, 2),
            ],
            'uniquesApproximate' => $result['uniquesApproximate'],
            'sparkCategories' => array_column($series, 'bucket'),
            'requestsSpark' => array_map(fn ($b) => (int) ($b['requests'] ?? 0), $series),
            'uniquesSpark' => array_map(fn ($b) => (int) ($b['uniqueVisitors'] ?? 0), $series),
            'bandwidthSpark' => array_map(fn ($b) => (int) ($b['bytesIn'] ?? 0) + (int) ($b['bytesOut'] ?? 0), $series),
            'errorsSpark' => array_map(fn ($b) => (int) ($b['s4xx'] ?? 0) + (int) ($b['s5xx'] ?? 0), $series),
        ]);
    }

    /**
     * @return array{active: list<array<string, mixed>>, recent: list<array<string, mixed>>}
     */
    private function deployments(): array
    {
        $deployments = LoadDashboardDeployments::make();
        $applicationIds = $deployments->teamApplicationIds(currentTeam()->id);

        return [
            'active' => $deployments->active($applicationIds)->map(fn (ApplicationDeploymentQueue $deployment): array => $this->deploymentItem($deployment))->values()->all(),
            'recent' => $deployments->recent($applicationIds)->map(fn (ApplicationDeploymentQueue $deployment): array => $this->deploymentItem($deployment))->values()->all(),
        ];
    }

    /**
     * @return array<string, mixed>
     */
    private function deploymentItem(ApplicationDeploymentQueue $deployment): array
    {
        [$status, $statusType] = LoadDashboardDeployments::statusMeta($deployment);
        $environment = $deployment->application?->environment;

        return [
            'uuid' => $deployment->deployment_uuid,
            'url' => $deployment->deployment_url,
            'applicationName' => $deployment->application_name,
            'pullRequestId' => $deployment->pull_request_id ?: null,
            'environmentPath' => collect([$environment?->project?->name, $environment?->name])->filter()->join(' / '),
            'serverName' => $deployment->server_name,
            'status' => $status,
            'statusType' => $statusType,
            'spinning' => $deployment->status === 'in_progress',
            'createdAt' => $deployment->created_at?->toIso8601String(),
            'createdAtTitle' => $deployment->created_at?->toDayDateTimeString(),
            'createdAtHuman' => $deployment->created_at?->diffForHumans(),
            'finishedAt' => $deployment->finished_at?->toIso8601String(),
            'finishedAtTitle' => $deployment->finished_at?->toDayDateTimeString(),
            'finishedAtHuman' => $deployment->finished_at?->diffForHumans(),
        ];
    }

    /**
     * @return array<string, mixed>
     */
    private function projectItem(Project $project, bool $canCreate): array
    {
        $firstEnvironment = $project->environments->first();

        return [
            'uuid' => $project->uuid,
            'name' => $project->name,
            'description' => $project->description,
            'iconUrl' => $project->icon_path ? project_icon_url($project) : null,
            'href' => $project->navigateTo(false),
            'environmentCount' => $project->environments->count(),
            'resourceCount' => LoadDashboard::projectResourceCount($project),
            'addResourceHref' => $firstEnvironment && $canCreate ? route('project.resource.create', [
                'project_uuid' => $project->uuid,
                'environment_uuid' => $firstEnvironment->uuid,
            ], absolute: false) : null,
            'settingsHref' => Gate::allows('update', $project) ? route('project.edit', ['project_uuid' => $project->uuid], absolute: false) : null,
        ];
    }

    /**
     * The UUIDs of the first ITEM_LIMIT items for each sort, sorted on the server like Livewire (natural, case-insensitive).
     *
     * @param  list<string>  $sorts
     * @param  callable(string): Collection<int, Project|Server>  $sort
     * @return array<string, list<string>>
     */
    private function orders(array $sorts, callable $sort): array
    {
        $orders = [];
        foreach ($sorts as $value) {
            $orders[$value] = $sort($value)->take(Dashboard::ITEM_LIMIT)->pluck('uuid')->values()->all();
        }

        return $orders;
    }
}
