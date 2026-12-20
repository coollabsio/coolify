<?php

namespace App\Actions\Dashboard;

use App\Models\Project;
use App\Models\Server;
use App\Models\Star;
use App\Models\TeamInvitation;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\MorphTo;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The lists of the dashboard: projects, starred resources, pending invitations, the status of a server, and the
 * sorting of the project and server tables. The Livewire dashboard (Livewire\Dashboard) and its Svelte version
 * (Web\Dashboard\DashboardController) use this action.
 */
class LoadDashboard
{
    use AsAction;

    /** The dashboard shows only the first projects and servers of the sorted lists. */
    public const ITEM_LIMIT = 8;

    public const PROJECT_SORT_COLUMNS = ['name', 'resources', 'description'];

    public const SERVER_SORT_COLUMNS = ['name', 'description', 'status'];

    /**
     * The projects of the current team with their environments and resource counts.
     *
     * @return Collection<int, Project>
     */
    public function projects(): Collection
    {
        return Project::ownedByCurrentTeam()
            ->with(['environments:id,uuid,name,project_id'])
            ->withCount([
                'applications',
                'services',
                'postgresqls',
                'redis',
                'keydbs',
                'dragonflies',
                'clickhouses',
                'influxdbs',
                'mongodbs',
                'mysqls',
                'mariadbs',
                'sqlites',
            ])
            ->get();
    }

    /**
     * Resources the user starred, in the team, that the user can still see, in the order the user chose.
     *
     * @return Collection<int, array{star_id: int, resource: Model, name: string, context: string, href: string}>
     */
    public function starredResources(User $user, int $teamId, bool $showsTeamSections): Collection
    {
        return $user->stars()
            ->whereIn('starrable_type', Star::STARRABLE_TYPES)
            ->with(['starrable' => fn (MorphTo $morphTo) => $morphTo->morphWith(
                collect(Star::STARRABLE_TYPES)->reject(Server::class)->mapWithKeys(fn (string $type) => [$type => ['environment.project']])->all()
            )])
            ->orderBy('position')
            ->orderBy('id')
            ->get()
            ->filter(function (Star $star) use ($user, $teamId, $showsTeamSections): bool {
                $resource = $star->starrable;

                if (! $resource) {
                    return false;
                }

                if ($resource instanceof Server) {
                    return $showsTeamSections && $resource->team_id === $teamId && $user->can('view', $resource);
                }

                return $resource->environment?->project?->team_id === $teamId && $user->can('view', $resource);
            })
            ->map(fn (Star $star) => [
                'star_id' => $star->id,
                'resource' => $star->starrable,
                'name' => $star->starrable->name,
                'context' => $star->starrable instanceof Server
                    ? 'Server'
                    : $star->starrable->environment->project->name.' / '.$star->starrable->environment->name,
                'href' => $star->starrable instanceof Server
                    ? route('server.show', ['server_uuid' => $star->starrable->uuid])
                    : $star->starrable->link(),
            ])
            ->values();
    }

    public function unstar(User $user, int $starId): void
    {
        $user->stars()->whereKey($starId)->delete();
    }

    /**
     * Saves the order of the starred cards after a drag and drop. Stars of other teams keep their positions.
     *
     * @param  list<int>  $starIds
     */
    public function reorderStars(User $user, array $starIds): void
    {
        $stars = $user->stars()->whereKey($starIds)->get()->keyBy('id');

        foreach (array_values($starIds) as $position => $starId) {
            $stars->get((int) $starId)?->update(['position' => $position]);
        }
    }

    /**
     * Unexpired invitations for the user's email to teams the user has not joined yet.
     *
     * Uses hasExpired() instead of isValid() so rendering never deletes invitations or users.
     * An account that an invitation created sees none: it accepts only with the link that the invitation sent.
     *
     * @return Collection<int, TeamInvitation>
     */
    public function pendingInvitations(?User $user): Collection
    {
        if (! $user || $user->created_by_invitation) {
            return collect();
        }

        return TeamInvitation::query()
            ->where('email', strtolower($user->email))
            ->whereHas('team')
            ->whereNotIn('team_id', $user->teams()->select('teams.id'))
            ->with('team:id,name')
            ->oldest()
            ->get()
            ->reject(fn (TeamInvitation $invitation) => $invitation->hasExpired())
            ->values();
    }

    public static function projectResourceCount(Project $project): int
    {
        return $project->applications_count + $project->services_count + $project->postgresqls_count
            + $project->redis_count + $project->keydbs_count + $project->dragonflies_count
            + $project->clickhouses_count + $project->influxdbs_count + $project->mongodbs_count + $project->mysqls_count
            + $project->mariadbs_count + $project->sqlites_count;
    }

    /**
     * @return array{0: string, 1: 'success'|'warning'|'error'} label and badge type
     */
    public static function serverStatus(Server $server): array
    {
        $proxyNeedsAttention = $server->proxySet() && ($server->proxy->status !== 'running' || $server->hasCurrentTraefikOutdatedInfo());
        $sentinelNeedsAttention = $server->isSentinelEnabled() && $server->sentinelStatus() === 'out_of_sync';

        return match (true) {
            $server->settings->force_disabled => ['Disabled', 'error'],
            ! $server->settings->is_reachable && ! $server->settings->is_usable => ['Unavailable', 'error'],
            ! $server->settings->is_reachable => ['Unreachable', 'error'],
            ! $server->settings->is_usable => ['Not ready', 'warning'],
            $proxyNeedsAttention || $sentinelNeedsAttention => ['Attention required', 'warning'],
            default => ['Operational', 'success'],
        };
    }

    /**
     * @param  Collection<int, Project>  $projects
     * @return Collection<int, Project>
     */
    public static function sortProjects(Collection $projects, string $sort): Collection
    {
        return self::sortItems($projects, $sort, fn (Project $project, string $column): int|string => match ($column) {
            'resources' => self::projectResourceCount($project),
            'description' => (string) $project->description,
            default => $project->name,
        });
    }

    /**
     * @param  Collection<int, Server>  $servers
     * @param  (callable(Server): string)|null  $status  the status label of a server (serverStatus() by default)
     * @return Collection<int, Server>
     */
    public static function sortServers(Collection $servers, string $sort, ?callable $status = null): Collection
    {
        $status ??= fn (Server $server): string => self::serverStatus($server)[0];

        return self::sortItems($servers, $sort, fn (Server $server, string $column): string => match ($column) {
            'description' => (string) $server->description,
            'status' => $status($server),
            default => $server->name,
        });
    }

    /**
     * @param  list<string>  $columns
     */
    public static function isValidSort(string $sort, array $columns): bool
    {
        [$column, $direction] = array_pad(explode('-', $sort, 2), 2, null);

        return in_array($column, $columns, true) && in_array($direction, ['asc', 'desc'], true);
    }

    /**
     * Sorts by the column of a `column-direction` sort value, with the name as tie-breaker.
     *
     * @param  callable(mixed, string): (int|string)  $value
     */
    private static function sortItems(Collection $items, string $sort, callable $value): Collection
    {
        [$column, $direction] = explode('-', $sort, 2);

        return $items
            ->sortBy(fn ($item) => $item->name, SORT_NATURAL | SORT_FLAG_CASE)
            ->sortBy(fn ($item) => $value($item, $column), SORT_NATURAL | SORT_FLAG_CASE, $direction === 'desc')
            ->values();
    }
}
