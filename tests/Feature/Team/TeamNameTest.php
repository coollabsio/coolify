<?php

use App\Livewire\Team\Create as TeamCreate;
use App\Livewire\Team\Index as TeamIndex;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::query()->delete();
    $settings = new InstanceSettings;
    $settings->id = 0;
    $settings->save();
});

test('a new user can save the settings of the personal team that Coolify created', function (string $userName, string $teamName) {
    $user = User::factory()->create(['name' => $userName]);
    $team = $user->teams()->where('personal_team', true)->firstOrFail();
    expect($team->name)->toBe($teamName);

    $this->actingAs($user);
    session(['currentTeam' => $team]);

    Livewire::test(TeamIndex::class)
        ->set('description', 'Updated description')
        ->call('submit')
        ->assertHasNoErrors();

    expect($team->fresh()->description)->toBe('Updated description');
})->with([
    'plain name' => ['Andras', 'Andras Team'],
    'apostrophe' => ["O'Brien", 'OBrien Team'],
    'html tag' => ['<b>Bob</b>', 'Bob Team'],
    'no allowed character' => ['🚀', 'Personal Team'],
    'longest name' => [str_repeat('a', 255), str_repeat('a', 250).' Team'],
]);

test('a new team name may not contain an apostrophe or html', function (string $name, bool $isCreated) {
    $owner = User::factory()->create();
    $this->actingAs($owner);
    session(['currentTeam' => $owner->teams()->firstOrFail()]);

    Livewire::test(TeamCreate::class)
        ->set('name', $name)
        ->call('submit');

    expect(Team::query()->where('name', $name)->exists())->toBe($isCreated);
})->with([
    'allowed characters' => ['Platform Team', true],
    'apostrophe' => ["O'Brien's Team", false],
    'html tag' => ['<b>Team</b>', false],
]);

test('the upgrade renames personal teams that still have the old default name', function () {
    $oldDefault = Team::factory()->create(['name' => "Andras's Team", 'personal_team' => true]);
    $oldDefaultWithApostrophe = Team::factory()->create(['name' => "O'Brien's Team", 'personal_team' => true]);
    $renamedPersonal = Team::factory()->create(['name' => 'Ops', 'personal_team' => true]);
    $sharedTeam = Team::factory()->create(['name' => "Bob's Team", 'personal_team' => false]);

    $migration = require database_path('migrations/2026_12_05_095534_rename_default_personal_team_names.php');
    $migration->up();

    expect($oldDefault->fresh()->name)->toBe('Andras Team')
        ->and($oldDefaultWithApostrophe->fresh()->name)->toBe('OBrien Team')
        ->and($renamedPersonal->fresh()->name)->toBe('Ops')
        ->and($sharedTeam->fresh()->name)->toBe("Bob's Team");
});
