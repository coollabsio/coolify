<?php

use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;

uses(RefreshDatabase::class);

/*
 * The Svelte integration tokens page (Web\Security\IntegrationTokenController) with the Hetzner DNS and
 * DigitalOcean DNS providers, like Livewire IntegrationTokenForm and IntegrationTokenEditor.
 */

beforeEach(function () {
    InstanceSettings::query()->forceCreate(['id' => 0]);
    $this->team = Team::factory()->create();
    $this->admin = User::factory()->create();
    $this->admin->teams()->attach($this->team, ['role' => 'admin']);
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);
});

test('the Svelte page adds a Hetzner DNS token with the DNS capability and lists its zones', function () {
    fakeHetznerDns(zones: [[['id' => 11, 'name' => 'example.com', 'mode' => 'primary'], ['id' => 12, 'name' => 'secondary.example', 'mode' => 'secondary']]]);

    $this->post('/security/integration-tokens', [
        'teamId' => $this->team->id,
        'provider' => 'hetzner',
        'name' => 'Production DNS',
        'token' => 'hetzner-token',
        'capabilities' => ['dns'],
        'automaticDns' => true,
        'proxiedDns' => false,
    ])->assertOk();

    $token = IntegrationToken::query()->where('team_id', $this->team->id)->sole();
    expect($token->provider)->toBe('hetzner')
        ->and($token->capabilities)->toBe(['dns'])
        ->and($token->automaticDnsEnabled())->toBeTrue();

    $this->post("/security/integration-tokens/{$token->uuid}/zones")->assertOk();

    expect($token->dnsZones()->pluck('name')->all())->toBe(['example.com']);
});

test('the Svelte page does not add a DigitalOcean DNS token that cannot list domains', function () {
    Http::fake(['api.digitalocean.com/*' => Http::response(['id' => 'unauthorized'], 401)]);

    $this->post('/security/integration-tokens', [
        'teamId' => $this->team->id,
        'provider' => 'digitalocean',
        'name' => 'Production DNS',
        'token' => 'bad-token',
        'capabilities' => ['dns'],
        'automaticDns' => true,
        'proxiedDns' => false,
    ])->assertOk();

    expect(IntegrationToken::query()->where('team_id', $this->team->id)->exists())->toBeFalse();
});
