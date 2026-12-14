<?php

use App\Models\InstanceSettings;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Blade;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
});

it('does not render the model of canResource into the page', function () {
    $team = Team::factory()->create(['name' => 'leaky-team-name-7f3a', 'description' => 'leaky-team-description-7f3a']);

    $html = Blade::render(<<<'BLADE'
        <x-modal-input title="Edit team" buttonTitle="Edit"
            canGate="update" :canResource="$team">
            <span>modal body</span>
        </x-modal-input>
    BLADE, ['team' => $team]);

    expect($html)
        ->not->toContain('leaky-team-name-7f3a')
        ->not->toContain('leaky-team-description-7f3a')
        ->toContain('modal body');
});
