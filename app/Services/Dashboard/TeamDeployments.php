<?php

namespace App\Services\Dashboard;

use App\Enums\ApplicationDeploymentStatus;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Project;
use App\Models\Server;
use Illuminate\Contracts\Pagination\LengthAwarePaginator;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Collection;
use Illuminate\Support\Str;

/**
 * The Deployments page: every deployment of the current team, newest first, with its search and filters.
 * Livewire\Deployments\Index and its Svelte version (Web\Deployments\DeploymentsController) use this class.
 */
class TeamDeployments
{
    public const FILTERS = ['search', 'project', 'server', 'source', 'status'];

    public function __construct(private readonly int $teamId) {}

    public static function forCurrentTeam(): self
    {
        return new self(currentTeam()->id);
    }

    /**
     * The page size between 10 and 100 rows.
     */
    public static function clampPerPage(int $perPage): int
    {
        return max(10, min(100, $perPage));
    }

    /**
     * The options of the filters. A project, server, or source filter with one choice or less is null (hidden).
     *
     * @return array{projectOptions: ?array<int, array{value: string, label: string}>, serverOptions: ?array<int, array{value: string, label: string}>, sourceOptions: ?array<int, array{value: string, label: string}>, statusOptions: array<int, array{value: string, label: string}>}
     */
    public function filterOptions(): array
    {
        $projects = Project::ownedByCurrentTeam()->orderBy('name')->get(['id', 'name']);
        $servers = Server::ownedByCurrentTeamCached()->sortBy('name')->values();
        $sources = $this->baseQuery()->whereNotNull('git_type')->distinct()->orderBy('git_type')->pluck('git_type');
        $statuses = collect(ApplicationDeploymentStatus::cases())->pluck('value');

        $options = fn (Collection $items, string $all): array => [
            ['value' => 'all', 'label' => $all],
            ...$items->all(),
        ];

        return [
            'projectOptions' => $projects->count() > 1 ? $options($projects->map(fn ($p) => ['value' => (string) $p->id, 'label' => $p->name]), 'All projects') : null,
            'serverOptions' => $servers->count() > 1 ? $options($servers->map(fn ($s) => ['value' => (string) $s->id, 'label' => $s->name]), 'All servers') : null,
            'sourceOptions' => $sources->count() > 1 ? $options($sources->map(fn ($s) => ['value' => $s, 'label' => Str::headline($s)]), 'All sources') : null,
            'statusOptions' => $options($statuses->map(fn ($s) => ['value' => $s, 'label' => Str::headline($s)]), 'All statuses'),
        ];
    }

    /**
     * @param  array{search?: string, project?: string, server?: string, source?: string, status?: string}  $filters  'all' (or '' for search) means no filter
     * @return LengthAwarePaginator<int, ApplicationDeploymentQueue>
     */
    public function paginate(array $filters, int $perPage): LengthAwarePaginator
    {
        $search = trim($filters['search'] ?? '');
        $project = $filters['project'] ?? 'all';
        $server = $filters['server'] ?? 'all';
        $source = $filters['source'] ?? 'all';
        $status = $filters['status'] ?? 'all';

        return $this->baseQuery()
            ->with([
                'application' => fn ($query) => $query->withoutGlobalScope('withRelations')->select(['id', 'environment_id']),
                'application.environment.project',
            ])
            ->when($search !== '', fn (Builder $query) => $query->where(fn (Builder $query) => $query
                ->whereLike('application_name', "%{$search}%")
                ->orWhereLike('server_name', "%{$search}%")
                ->orWhereLike('commit', "%{$search}%")
                ->orWhereLike('commit_message', "%{$search}%")))
            ->when($project !== 'all', fn (Builder $query) => $query->whereIn('application_id', $this->projectApplicationIds((int) $project)))
            ->when($server !== 'all', fn (Builder $query) => $query->where('server_id', (int) $server))
            ->when($source !== 'all', fn (Builder $query) => $query->where('git_type', $source))
            ->when($status !== 'all', fn (Builder $query) => $query->where('status', $status))
            ->orderByDesc('id')
            ->paginate(self::clampPerPage($perPage));
    }

    /**
     * Scoped by application, like the dashboard: a transferred server keeps the old team's deployment rows.
     */
    private function baseQuery(): Builder
    {
        return ApplicationDeploymentQueue::query()->ownedByTeam($this->teamId);
    }

    /**
     * application_id is varchar, so a whereHas join to applications.id (bigint) fails on PostgreSQL.
     *
     * @return Collection<int, string>
     */
    private function projectApplicationIds(int $projectId): Collection
    {
        return Application::withTrashed()
            ->withoutGlobalScope('withRelations')
            ->whereRelation('environment', 'project_id', $projectId)
            ->pluck('id')
            ->map(fn ($id) => (string) $id);
    }
}
