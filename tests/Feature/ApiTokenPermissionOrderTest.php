<?php

use App\Livewire\Security\ApiTokens;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0, 'is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->owner->teams()->attach($this->team, ['role' => 'owner']);

    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);
});

/*
 * The browser sends a checkbox change of the permission list by position ("form.permissions.<index>").
 * The positions it uses are the positions of its own copy of the list, so the server must keep that order.
 */
test('unchecking read after checking delete creates a delete-only token', function () {
    Livewire::test(ApiTokens::class)
        ->set('form.description', 'delete-only')
        // Check "Delete": the browser appends it to ['read'].
        ->set('form.permissions.1', 'delete')
        // Uncheck "Read": the browser removes position 0 of ['read', 'delete'].
        ->set('form.permissions.0', '__rm__')
        ->call('addNewToken');

    expect($this->owner->tokens()->sole()->abilities)->toBe(['delete']);
});

test('the permissions of a token are stored in a stable order', function () {
    Livewire::test(ApiTokens::class)
        ->set('form.description', 'read-and-deploy')
        // Check "Deploy": the browser appends it to ['read'], so the list is ['read', 'deploy'].
        ->set('form.permissions.1', 'deploy')
        ->call('addNewToken');

    expect($this->owner->tokens()->sole()->abilities)->toBe(['deploy', 'read']);
});
