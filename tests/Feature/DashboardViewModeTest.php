<?php

use App\Livewire\Dashboard;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cookie;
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

it('remembers the view of the dashboard servers section', function () {
    Livewire::test(Dashboard::class)->call('saveListView', 'dashboard_servers', 'grid');

    expect(Cookie::queued("coolify_{$this->user->id}_dashboard_servers_view")?->getValue())->toBe('grid');

    $this->withUnencryptedCookie("coolify_{$this->user->id}_dashboard_servers_view", 'grid')
        ->get(route('dashboard'))
        ->assertOk()
        ->assertSee("viewMode: 'grid'", false);
});
