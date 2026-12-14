<?php

use App\Livewire\Settings\Advanced;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Once;
use Livewire\Livewire;

uses(RefreshDatabase::class);

test('instance admin can toggle registration via listbox instantSave', function () {
    $rootTeam = Team::find(0) ?? Team::factory()->create(['id' => 0]);
    Server::factory()->create(['id' => 0, 'team_id' => $rootTeam->id]);
    $settings = InstanceSettings::forceCreate([
        'id' => 0,
        'is_registration_enabled' => false,
        'disable_two_step_confirmation' => false,
    ]);
    Once::flush();

    $user = User::factory()->create();
    $rootTeam->members()->attach($user->id, ['role' => 'admin']);

    $this->actingAs($user);
    session(['currentTeam' => ['id' => $rootTeam->id]]);

    Livewire::test(Advanced::class)
        ->assertSet('is_registration_enabled', false)
        ->set('is_registration_enabled', true)
        ->call('instantSave')
        ->assertDispatched('success');

    expect((bool) $settings->fresh()->is_registration_enabled)->toBeTrue();
});

test('instance admin can toggle two-step confirmation via listbox instantSave', function () {
    $rootTeam = Team::find(0) ?? Team::factory()->create(['id' => 0]);
    Server::factory()->create(['id' => 0, 'team_id' => $rootTeam->id]);
    $settings = InstanceSettings::forceCreate([
        'id' => 0,
        'is_registration_enabled' => true,
        'disable_two_step_confirmation' => false,
    ]);
    Once::flush();

    $user = User::factory()->create();
    $rootTeam->members()->attach($user->id, ['role' => 'admin']);

    $this->actingAs($user);
    session(['currentTeam' => ['id' => $rootTeam->id]]);

    Livewire::test(Advanced::class)
        ->assertSet('disable_two_step_confirmation', false)
        ->set('disable_two_step_confirmation', true)
        ->call('instantSave')
        ->assertDispatched('success');

    expect((bool) $settings->fresh()->disable_two_step_confirmation)->toBeTrue();
});

test('instance admin can configure the image CDN URL at runtime', function () {
    $rootTeam = Team::find(0) ?? Team::factory()->create(['id' => 0]);
    Server::factory()->create(['id' => 0, 'team_id' => $rootTeam->id]);
    $settings = InstanceSettings::forceCreate(['id' => 0]);
    Once::flush();

    $user = User::factory()->create();
    $rootTeam->members()->attach($user->id, ['role' => 'admin']);

    $this->actingAs($user);
    session(['currentTeam' => ['id' => $rootTeam->id]]);

    Livewire::test(Advanced::class)
        ->set('image_cdn_url', 'https://images.example.com/media/')
        ->call('submit')
        ->assertHasNoErrors()
        ->assertDispatched('success');

    expect($settings->fresh()->image_cdn_url)->toBe('https://images.example.com/media');
});

test('open API allowlist warning is hidden when API access is disabled', function () {
    $rootTeam = Team::find(0) ?? Team::factory()->create(['id' => 0]);
    Server::factory()->create(['id' => 0, 'team_id' => $rootTeam->id]);
    InstanceSettings::forceCreate([
        'id' => 0,
        'is_api_enabled' => false,
        'allowed_ips' => null,
    ]);
    Once::flush();

    $user = User::factory()->create();
    $rootTeam->members()->attach($user->id, ['role' => 'admin']);

    $this->actingAs($user);
    session(['currentTeam' => ['id' => $rootTeam->id]]);

    Livewire::test(Advanced::class)
        ->assertSet('is_api_enabled', false)
        ->assertDontSee('API access is open to every source');
});

test('open API allowlist warning is shown when API access is enabled without allowlist', function () {
    $rootTeam = Team::find(0) ?? Team::factory()->create(['id' => 0]);
    Server::factory()->create(['id' => 0, 'team_id' => $rootTeam->id]);
    InstanceSettings::forceCreate([
        'id' => 0,
        'is_api_enabled' => true,
        'allowed_ips' => null,
    ]);
    Once::flush();

    $user = User::factory()->create();
    $rootTeam->members()->attach($user->id, ['role' => 'admin']);

    $this->actingAs($user);
    session(['currentTeam' => ['id' => $rootTeam->id]]);

    Livewire::test(Advanced::class)
        ->assertSet('is_api_enabled', true)
        ->assertSee('API access is open to every source');
});

test('saving the API allowlist rejects a subnet mask that is not a whole number', function (string $allowedIps) {
    $rootTeam = Team::find(0) ?? Team::factory()->create(['id' => 0]);
    Server::factory()->create(['id' => 0, 'team_id' => $rootTeam->id]);
    $settings = InstanceSettings::forceCreate(['id' => 0, 'allowed_ips' => '203.0.113.0/24']);
    Once::flush();

    $user = User::factory()->create();
    $rootTeam->members()->attach($user->id, ['role' => 'admin']);

    $this->actingAs($user);
    session(['currentTeam' => ['id' => $rootTeam->id]]);

    Livewire::test(Advanced::class)
        ->set('allowed_ips', $allowedIps)
        ->call('submit');

    expect($settings->fresh()->allowed_ips)->toBe('203.0.113.0/24');
})->with([
    'decimal mask' => '203.0.113.0/8.0',
    'fractional mask' => '203.0.113.0/.24',
    'IPv6 decimal mask' => '2001:db8::/32.5',
]);

test('changing a listbox keeps the stored API allowlist when the Allowed IPs field is not valid', function (string $allowedIps) {
    $rootTeam = Team::find(0) ?? Team::factory()->create(['id' => 0]);
    Server::factory()->create(['id' => 0, 'team_id' => $rootTeam->id]);
    $settings = InstanceSettings::forceCreate(['id' => 0, 'allowed_ips' => '203.0.113.0/24', 'is_mcp_server_enabled' => false]);
    Once::flush();

    $user = User::factory()->create();
    $rootTeam->members()->attach($user->id, ['role' => 'admin']);

    $this->actingAs($user);
    session(['currentTeam' => ['id' => $rootTeam->id]]);

    Livewire::test(Advanced::class)
        ->set('allowed_ips', $allowedIps)
        ->set('is_mcp_server_enabled', true)
        ->call('instantSave')
        ->assertHasErrors('allowed_ips')
        ->assertDispatched('error')
        ->assertNotDispatched('success');

    expect($settings->fresh()->allowed_ips)->toBe('203.0.113.0/24');
})->with([
    'missing mask' => '203.0.113.0/',
    'fractional mask' => '203.0.113.0/.24',
    'not an address' => 'not-an-ip',
]);

test('changing a listbox saves a valid Allowed IPs field', function () {
    $rootTeam = Team::find(0) ?? Team::factory()->create(['id' => 0]);
    Server::factory()->create(['id' => 0, 'team_id' => $rootTeam->id]);
    $settings = InstanceSettings::forceCreate(['id' => 0, 'allowed_ips' => '203.0.113.0/24', 'is_mcp_server_enabled' => false]);
    Once::flush();

    $user = User::factory()->create();
    $rootTeam->members()->attach($user->id, ['role' => 'admin']);

    $this->actingAs($user);
    session(['currentTeam' => ['id' => $rootTeam->id]]);

    Livewire::test(Advanced::class)
        ->set('allowed_ips', '198.51.100.0/24')
        ->set('is_mcp_server_enabled', true)
        ->call('instantSave')
        ->assertHasNoErrors()
        ->assertDispatched('success');

    $settings->refresh();
    expect($settings->allowed_ips)->toBe('198.51.100.0/24')
        ->and((bool) $settings->is_mcp_server_enabled)->toBeTrue();
});
