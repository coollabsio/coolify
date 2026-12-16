<?php

use App\Livewire\Dashboard;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();

    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));

    $this->user = User::factory()->create();
    $this->team = Team::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'owner']);

    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

it('sorts servers by name and status', function () {
    $privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $servers = collect(['alpha-host', 'bravo-host', 'charlie-host'])->map(fn (string $name) => Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => $privateKey->id,
        'name' => $name,
    ]));
    $servers[1]->settings->update(['is_reachable' => true, 'is_usable' => true]);
    $servers[2]->settings->update(['force_disabled' => true]);

    Livewire::test(Dashboard::class)
        ->assertSeeInOrder(['alpha-host', 'bravo-host', 'charlie-host'])
        ->call('setServerSort', 'name-desc')
        ->assertSeeInOrder(['charlie-host', 'bravo-host', 'alpha-host'])
        ->call('setServerSort', 'status-asc')
        ->assertSeeHtml('aria-label="Sort by status, sorted ascending"')
        // Disabled, Operational, Unavailable
        ->assertSeeInOrder(['charlie-host', 'bravo-host', 'alpha-host'])
        ->call('setServerSort', 'status')
        ->assertSet('serverSort', 'status-asc');
});
