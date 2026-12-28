<?php

namespace App\Http\Controllers\Web\Account;

use App\Actions\Team\SwitchCurrentTeam;
use App\Http\Controllers\Controller;
use App\Models\Team;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of "Select a team" (Livewire\SelectTeam).
 */
class SelectTeamController extends Controller
{
    public function show(): Response|RedirectResponse
    {
        $user = auth()->user();

        // A team is already active, or the user has at most one team: nothing to pick.
        if ($user->currentTeam() || $user->teams()->count() <= 1) {
            $resolved = $user->resolveStoredTeam();
            if ($resolved) {
                refreshSession($resolved);
            }

            return redirect()->route('dashboard');
        }

        return Inertia::render('Account/SelectTeam', [
            'teams' => $user->teams()->get()->map(fn (Team $team): array => [
                'id' => $team->id,
                'name' => $team->name,
            ])->values(),
            'url' => route('team.select.store', absolute: false),
        ]);
    }

    /**
     * Livewire: SelectTeam::selectTeam(). A team that the user is not a member of changes nothing.
     */
    public function store(Request $request, SwitchCurrentTeam $switchCurrentTeam): Response|RedirectResponse
    {
        $validated = $request->validate(['team_id' => ['required', 'integer']]);

        if (! $switchCurrentTeam->handle($request->user(), (int) $validated['team_id'])) {
            return $this->show();
        }

        return redirect()->route('dashboard');
    }
}
