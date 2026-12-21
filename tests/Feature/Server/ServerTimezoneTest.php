<?php

use App\Livewire\Server\Show;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0]);

    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $team]);

    $this->server = Server::factory()->create([
        'team_id' => $team->id,
        'ip' => '10.0.0.5',
        'description' => 'Region: West',
    ]);
    $this->server->settings()->update(['server_timezone' => 'UTC']);
});

it('saves the timezone without changing an existing description with a colon', function () {
    Livewire::test(Show::class, ['server_uuid' => $this->server->uuid])
        ->set('serverTimezone', 'Europe/Berlin')
        ->call('submit')
        ->assertNotDispatched('error');

    expect($this->server->fresh()->description)->toBe('Region: West')
        ->and($this->server->settings()->value('server_timezone'))->toBe('Europe/Berlin');
});

it('rejects a timezone update together with an invalid description edit', function () {
    Livewire::test(Show::class, ['server_uuid' => $this->server->uuid])
        ->set('description', 'Region: East')
        ->set('serverTimezone', 'Europe/Berlin')
        ->call('submit')
        ->assertDispatched('error');

    expect($this->server->fresh()->description)->toBe('Region: West')
        ->and($this->server->settings()->value('server_timezone'))->toBe('UTC');
});
