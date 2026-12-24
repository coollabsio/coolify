<?php

namespace App\Http\Controllers\Web\Team;

use App\Actions\Team\DeleteTeam;
use App\Http\Controllers\Controller;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Support\TeamLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of Team > Danger Zone (Livewire\Team\DangerZone). Like its mount(), only an owner of
 * the current team opens it (TeamPolicy::delete, 403 else). Delete team sends the id of the team that the page shows
 * (a team of the user, else 404) and authorizes `delete` on it again; DeleteTeam checks the role and the resources in
 * its transaction.
 */
class TeamDangerZoneController extends Controller
{
    private const BLOCKERS = [
        'projects' => ['label' => 'project', 'route' => 'project.index'],
        'servers' => ['label' => 'server', 'route' => 'server.index'],
        'nodes' => ['label' => 'node', 'route' => 'server.index'],
        'sources' => ['label' => 'Git source', 'route' => 'source.all'],
    ];

    public function index(Request $request): Response
    {
        $team = currentTeam();
        $this->authorize('delete', $team);

        return $this->page($request, $team);
    }

    /** Refresh of the resource list (refreshResources()). */
    public function refresh(Request $request): Response
    {
        $team = $this->team($request);
        $this->authorize('delete', $team);
        refreshSession($team);
        // The URL of the page that sent the request (for example with ?ui=svelte), like TeamController::respond().
        Inertia::resolveUrlUsing(function () use ($request): string {
            $referer = (string) $request->headers->get('referer');
            $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

            return route('team.danger-zone', absolute: false).($query ? '?'.$query : '');
        });

        return $this->page($request, currentTeam());
    }

    /** Delete team (DangerZone::delete()): JSON `{redirect}` or `{toast}` for the confirmation dialog. */
    public function destroy(Request $request): JsonResponse
    {
        $team = $this->team($request);
        try {
            $this->authorize('delete', $team);
            $newTeam = app(DeleteTeam::class)->handle($team, $request->user());
            refreshSession($newTeam);
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())]]);
        }

        return response()->json(['redirect' => route('team.index', absolute: false)]);
    }

    private function page(Request $request, Team $team): Response
    {
        $user = $request->user();
        $deletionBlockers = $team->deletionBlockers();
        $isOwner = $user->roleInTeam($team->id) === 'owner';
        $isDefaultTeam = session('currentTeam.id') === 0;
        $isLastOrPersonal = $user->teams()->count() === 1 || (bool) $user->currentTeam()->personal_team;
        $hasSubscription = (bool) $team->subscription;
        $showResources = ! $isDefaultTeam && ! $hasSubscription && ($team->projects->isNotEmpty() || $team->servers->isNotEmpty());

        return Inertia::render('Team/DangerZone', [
            'title' => 'Team Danger Zone | Coolify',
            'teamLayout' => TeamLayout::props($user, $team),
            'team' => ['id' => $team->id, 'name' => $team->name],
            'deletionState' => match (true) {
                ! $isOwner => 'notOwner',
                $isDefaultTeam => 'defaultTeam',
                $isLastOrPersonal => 'lastOrPersonal',
                $hasSubscription => 'subscription',
                $deletionBlockers === [] => 'deletable',
                default => 'blocked',
            },
            'subscriptionUrl' => route('subscription.show', absolute: false),
            'blockers' => collect($deletionBlockers)->map(fn (int $count, string $type): array => [
                'label' => $count.' '.str(self::BLOCKERS[$type]['label'])->plural($count),
                'href' => route(self::BLOCKERS[$type]['route'], absolute: false),
            ])->values()->all(),
            'canDelete' => Gate::allows('delete', $team),
            'resources' => $showResources ? [
                ...$team->projects->map(fn (Project $project): array => ['type' => 'Project', 'name' => $project->name, 'href' => route('project.show', ['project_uuid' => $project->uuid], absolute: false)])->all(),
                ...$team->servers->map(fn (Server $server): array => ['type' => 'Server', 'name' => $server->name, 'href' => route('server.show', ['server_uuid' => $server->uuid], absolute: false)])->all(),
            ] : null,
        ]);
    }

    /**
     * The team that the page was opened for: a team of the user, else 404.
     */
    private function team(Request $request): Team
    {
        $teamId = $request->input('teamId');
        if (! is_numeric($teamId)) {
            throw ValidationException::withMessages(['teamId' => 'The team is missing.']);
        }

        return $request->user()->teams()->whereKey((int) $teamId)->firstOrFail();
    }
}
