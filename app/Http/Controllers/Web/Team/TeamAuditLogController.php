<?php

namespace App\Http\Controllers\Web\Team;

use App\Http\Controllers\Controller;
use App\Models\AuditEvent;
use App\Support\TeamLayout;
use Illuminate\Http\Request;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of Team > Audit log (Livewire\Team\AuditLog). Like its boot(), only an admin or owner
 * of the current team opens it (403 else). The search, the filters, the sort, the page size, and the page are query
 * parameters of the page; the page reloads its `events` with them.
 */
class TeamAuditLogController extends Controller
{
    /** @var array<string, string> sort value prefix => audit_events column */
    private const SORT_COLUMNS = [
        'time' => 'created_at',
        'actor' => 'actor_name',
        'activity' => 'description',
        'source' => 'source',
    ];

    public function index(Request $request): Response
    {
        $team = currentTeam();
        abort_unless($team && $request->user()->isAdminOfTeam($team->id), 403);

        $search = is_string($request->query('search')) ? $request->query('search') : '';
        $action = is_string($request->query('action')) ? $request->query('action') : 'all';
        $source = is_string($request->query('source')) ? $request->query('source') : 'all';
        // updatedPerPage(): 10 to 100 rows.
        $perPage = $request->has('perPage') ? max(10, min(100, $request->integer('perPage'))) : 25;
        $sort = $this->sort($request->query('sort'));

        $teamId = $team->id;
        $canViewInstanceEvents = $teamId === 0 && isInstanceAdmin();
        $visibleEvents = AuditEvent::query()->visibleToTeam($teamId, $canViewInstanceEvents);
        $actionOptions = [
            ['value' => 'all', 'label' => 'All actions'],
            ...$visibleEvents->clone()
                ->select('action')
                ->distinct()
                ->orderBy('action')
                ->pluck('action')
                ->map(fn (string $action): array => ['value' => $action, 'label' => Str::headline($action)])
                ->all(),
        ];
        $events = AuditEvent::query()
            ->visibleToTeam($teamId, $canViewInstanceEvents)
            ->filtered(trim($search), $action, $source)
            ->when($sort !== 'time-desc', function ($query) use ($sort): void {
                [$column, $direction] = explode('-', $sort, 2);
                $query->orderBy(self::SORT_COLUMNS[$column], $direction);
            })
            ->latestFirst()
            ->paginate($perPage);

        return Inertia::render('Team/AuditLog', [
            'title' => 'Team Audit Log | Coolify',
            'teamLayout' => TeamLayout::props($request->user(), $team),
            'filters' => ['search' => $search, 'action' => $action, 'source' => $source, 'sort' => $sort, 'perPage' => $perPage],
            'actionOptions' => $actionOptions,
            'events' => [
                'data' => collect($events->items())->map(fn (AuditEvent $event): array => [
                    'id' => $event->id,
                    'actor' => $event->actor_name ?: Str::headline($event->actor_type),
                    'actorEmail' => $event->actor_email ?: null,
                    'actorTokenName' => $event->actor_token_name ?: null,
                    'description' => $event->description,
                    'event' => $event->event,
                    'source' => Str::upper($event->source),
                    'action' => Str::headline($event->action),
                    'createdAt' => $event->created_at->toIso8601String(),
                    'createdAtTitle' => $event->created_at->toDayDateTimeString(),
                    'createdAtHuman' => $event->created_at->diffForHumans(),
                    'changes' => filled($event->changes) ? collect($event->changes)->map(fn (array $change, string|int $field): array => [
                        'field' => Str::headline((string) $field),
                        'old' => $this->changeValue($change['old'] ?? null),
                        'new' => $this->changeValue($change['new'] ?? null),
                    ])->values()->all() : null,
                ])->all(),
                'from' => $events->firstItem() ?? 0,
                'to' => $events->lastItem() ?? 0,
                'total' => $events->total(),
                'currentPage' => $events->currentPage(),
                'lastPage' => $events->lastPage(),
            ],
        ]);
    }

    /**
     * setSort(): a known column and direction, else the default.
     */
    private function sort(mixed $sort): string
    {
        if (! is_string($sort)) {
            return 'time-desc';
        }
        [$column, $direction] = array_pad(explode('-', $sort, 2), 2, null);

        return array_key_exists($column, self::SORT_COLUMNS) && in_array($direction, ['asc', 'desc'], true) ? $sort : 'time-desc';
    }

    /**
     * A previous or new value as the Livewire view prints it.
     */
    private function changeValue(mixed $value): string
    {
        return (string) (is_array($value) ? json_encode($value, JSON_UNESCAPED_SLASHES) : (is_bool($value) ? ($value ? 'True' : 'False') : ($value ?? 'None')));
    }
}
