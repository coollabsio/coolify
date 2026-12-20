<?php

use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

it('opens pages of a team with a private key that cannot be decrypted', function () {
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::forceCreate(['id' => 0]);
    $team = Team::factory()->create(['show_boarding' => false]);
    $user = User::factory()->create();
    $team->members()->attach($user, ['role' => 'owner']);
    $key = PrivateKey::factory()->create(['team_id' => $team->id]);
    // Encrypted with another APP_KEY, for example before a key change.
    PrivateKey::query()->whereKey($key->id)->update(['private_key' => 'eyJpdiI6ImFiYyIsInZhbHVlIjoiZGVmIiwibWFjIjoiMTIzIn0=']);
    $this->withoutVite();
    $this->actingAs($user);
    session(['currentTeam' => $team]);

    $this->get(route('dashboard'))->assertOk()->assertSee('Private Keys');
});
