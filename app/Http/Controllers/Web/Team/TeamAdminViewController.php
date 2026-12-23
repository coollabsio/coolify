<?php

namespace App\Http\Controllers\Web\Team;

use App\Actions\Team\DeleteInstanceUser;
use App\Http\Controllers\Controller;
use App\Models\User;
use App\Support\TeamLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of Team > Admin View (Livewire\Team\AdminView): the users of the instance, for
 * instance admins only (others go to the dashboard, like mount()). The search, the team filter, the sort, the page
 * size, and the page are query parameters of the page.
 */
class TeamAdminViewController extends Controller
{
    private const SORTS = ['name_asc', 'name_desc', 'email_asc', 'email_desc'];

    private const TEAM_FILTERS = ['all', 'current', 'outside'];

    public function index(Request $request): Response|RedirectResponse
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }

        $search = is_string($request->query('search')) ? $request->query('search') : '';
        $teamFilter = in_array($request->query('teamFilter'), self::TEAM_FILTERS, true) ? $request->query('teamFilter') : 'all';
        $sort = in_array($request->query('sort'), self::SORTS, true) ? $request->query('sort') : 'name_asc';
        // updatedPerPage(): 1 to 100 rows.
        $perPage = $request->has('perPage') ? max(1, min(100, $request->integer('perPage'))) : 10;

        $trimmed = trim($search);
        $teamId = currentTeam()->id;
        $users = User::query()
            ->where('id', '!=', auth()->id())
            ->when($trimmed !== '', function ($query) use ($trimmed): void {
                $query->where(function ($query) use ($trimmed): void {
                    $query->where('name', 'like', "%{$trimmed}%")
                        ->orWhere('email', 'like', "%{$trimmed}%");
                });
            })
            ->when($teamFilter === 'current', function ($query) use ($teamId): void {
                $query->whereHas('teams', fn ($teamQuery) => $teamQuery->where('teams.id', $teamId));
            })
            ->when($teamFilter === 'outside', function ($query) use ($teamId): void {
                $query->whereDoesntHave('teams', fn ($teamQuery) => $teamQuery->where('teams.id', $teamId));
            })
            ->when($sort === 'name_desc', fn ($query) => $query->orderByDesc('name'))
            ->when($sort === 'email_asc', fn ($query) => $query->orderBy('email'))
            ->when($sort === 'email_desc', fn ($query) => $query->orderByDesc('email'))
            ->when($sort === 'name_asc', fn ($query) => $query->orderBy('name'))
            ->orderBy('id')
            ->paginate($perPage);

        return Inertia::render('Team/AdminView', [
            'title' => 'Team Admin | Coolify',
            'teamLayout' => TeamLayout::props($request->user(), currentTeam()),
            'filters' => ['search' => $search, 'teamFilter' => $teamFilter, 'sort' => $sort, 'perPage' => $perPage],
            'users' => [
                'data' => collect($users->items())->map(fn (User $user): array => [
                    'id' => $user->id,
                    'name' => $user->name,
                    'email' => $user->email,
                    'initial' => Str::upper(Str::substr($user->name ?: $user->email, 0, 1)),
                ])->all(),
                'from' => $users->firstItem() ?? 0,
                'to' => $users->lastItem() ?? 0,
                'total' => $users->total(),
                'currentPage' => $users->currentPage(),
                'lastPage' => $users->lastPage(),
            ],
        ]);
    }

    /**
     * Delete user (AdminView::delete()): instance admins only, with the password confirmation of the dialog.
     */
    public function destroy(Request $request): JsonResponse
    {
        abort_unless(isInstanceAdmin(), 403);
        $request->validate(['id' => ['required', 'integer']]);
        ensurePasswordConfirmation($request->input('password'));

        if ($error = DeleteInstanceUser::run($request->user(), $request->integer('id'))) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($error)]]);
        }

        return response()->json([]);
    }
}
