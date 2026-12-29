<?php

use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

it('records the account of the personal teams that exist before the upgrade', function () {
    $this->travelTo('2026-01-01 12:00:00');
    $rejoined = User::factory()->create();
    $rejoinedTeam = $rejoined->teams()->sole();
    $this->travelTo('2026-01-02 12:00:00');
    $other = User::factory()->create();
    $otherTeam = $other->teams()->sole();
    $other->teams()->attach($rejoinedTeam->id, ['role' => 'owner']);
    $rejoined->teams()->detach($rejoinedTeam->id);
    $rejoined->teams()->attach($rejoinedTeam->id, ['role' => 'owner']);
    $rejoined->teams()->attach($otherTeam->id, ['role' => 'owner']);
    $this->travelTo('2026-01-03 12:00:00');
    $recreatedTeam = $other->recreate_personal_team();
    $rejoined->teams()->attach($recreatedTeam->id, ['role' => 'owner']);
    $sharedTeam = Team::factory()->create();
    $other->teams()->attach($sharedTeam->id, ['role' => 'owner']);
    $emptyTeam = Team::factory()->personal()->create();
    Team::query()->update(['personal_team_user_id' => null]);

    (require database_path('migrations/2026_12_29_100000_add_personal_team_user_id_to_teams_table.php'))->up();

    expect($rejoinedTeam->refresh()->personal_team_user_id)->toBe($rejoined->id)
        ->and($otherTeam->refresh()->personal_team_user_id)->toBe($other->id)
        ->and($recreatedTeam->refresh()->personal_team_user_id)->toBe($other->id)
        ->and($sharedTeam->refresh()->personal_team_user_id)->toBeNull()
        ->and($emptyTeam->refresh()->personal_team_user_id)->toBeNull();
});
