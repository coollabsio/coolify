<?php

namespace App\Actions\Team;

use App\Models\Team;
use App\Models\User;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Validates and creates a team with the user as its owner, and switches the session to it. The Livewire
 * "New team" form (Livewire\Team\Create) and its Svelte version (Web\SearchController::storeTeam()) use this
 * action. Every user may create a team.
 */
class CreateTeam
{
    use AsAction;

    /**
     * @param  array{name?: mixed, description?: mixed}  $input
     *
     * @throws ValidationException
     */
    public function handle(User $user, array $input): Team
    {
        Validator::make($input, [
            'name' => ValidationPatterns::nameRules(),
            'description' => ValidationPatterns::descriptionRules(),
        ], ValidationPatterns::combinedMessages())->validate();

        $team = Team::create([
            'name' => $input['name'],
            'description' => $input['description'] ?? null,
            'personal_team' => false,
            'is_mcp_server_enabled' => true,
        ]);
        $user->teams()->attach($team, ['role' => 'owner']);
        refreshSession($team);

        return $team;
    }
}
