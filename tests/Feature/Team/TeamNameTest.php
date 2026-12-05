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

test('an owner can save the settings of the personal team that Coolify created', function () {
    $user = User::factory()->create(['name' => 'Andras']);
    $team = $user->teams()->where('personal_team', true)->firstOrFail();
    expect($team->name)->toBe("Andras's Team");

    $this->actingAs($user);
    session(['currentTeam' => $team]);

    Livewire::test(TeamIndex::class)
        ->set('description', 'Updated description')
        ->call('submit')
        ->assertHasNoErrors();

    expect($team->fresh()->description)->toBe('Updated description');
});

test('a new team name is checked against the allowed characters', function (string $name, bool $isCreated) {
    $owner = User::factory()->create();
    $this->actingAs($owner);
    session(['currentTeam' => $owner->teams()->firstOrFail()]);

    Livewire::test(TeamCreate::class)
        ->set('name', $name)
        ->call('submit');

    expect(Team::query()->where('name', $name)->exists())->toBe($isCreated);
})->with([
    'apostrophe' => ["O'Brien's Team", true],
    'html tag' => ['<b>Team</b>', false],
    'quote' => ['Team "Ops"', false],
]);
