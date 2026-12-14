<?php

use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Once;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('constants.coolify.self_hosted', true);

    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);

    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);

    session(['currentTeam' => $team]);
    $this->token = $user->createToken('read', ['read'])->plainTextToken;
});

it('reports success false when the API is disabled', function () {
    InstanceSettings::query()->whereKey(0)->update(['is_api_enabled' => false]);
    Once::flush();

    $this->withToken($this->token)
        ->getJson('/api/v1/version')
        ->assertForbidden()
        ->assertExactJson(['success' => false, 'message' => 'API is disabled.']);
});

it('reports success false when the client IP is not in the allow-list', function () {
    InstanceSettings::query()->where('id', 0)->update(['allowed_ips' => '192.0.2.10']);
    Once::flush();

    $this->withToken($this->token)
        ->getJson('/api/v1/version')
        ->assertForbidden()
        ->assertExactJson(['success' => false, 'message' => 'You are not allowed to access the API.']);
});

it('does not let an allow-list entry with a malformed mask open the API to every source', function (string $allowedIps, string $clientIp) {
    InstanceSettings::query()->where('id', 0)->update(['allowed_ips' => $allowedIps]);
    Once::flush();

    $this->withToken($this->token)
        ->withServerVariables(['REMOTE_ADDR' => $clientIp])
        ->getJson('/api/v1/version')
        ->assertForbidden()
        ->assertExactJson(['success' => false, 'message' => 'You are not allowed to access the API.']);
})->with([
    'missing mask' => ['203.0.113.0/', '198.51.100.7'],
    'fractional mask' => ['203.0.113.0/.24', '198.51.100.7'],
    'decimal mask' => ['203.0.113.0/0.5', '198.51.100.7'],
    'missing IPv6 mask next to a valid entry' => ['192.0.2.10,2001:db8::/', '2001:db9::7'],
]);

it('still allows a client inside a valid range listed after a malformed entry', function () {
    InstanceSettings::query()->where('id', 0)->update(['allowed_ips' => '203.0.113.0/,198.51.100.0/24']);
    Once::flush();

    $this->withToken($this->token)
        ->withServerVariables(['REMOTE_ADDR' => '198.51.100.7'])
        ->getJson('/api/v1/version')
        ->assertOk();
});

it('reports success false when the client IP is not in the allow-list on the IP-only route group', function () {
    InstanceSettings::query()->where('id', 0)->update(['allowed_ips' => '192.0.2.10']);
    Once::flush();

    $this->withToken($this->token)
        ->getJson('/api/v1/disable')
        ->assertForbidden()
        ->assertExactJson(['success' => false, 'message' => 'You are not allowed to access the API.']);
});
