<?php

use App\Jobs\ValidateNewCloudServerJob;
use App\Models\CloudProviderToken;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use App\Models\UserChangelogRead;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Http;

uses(RefreshDatabase::class);

/**
 * What an account that DecideWhatToDoWithUser blocks can still do: a Cloud team without an active plan, and a team
 * in onboarding. The Svelte pages send their own requests, so each endpoint needs an allowed path, where the
 * Livewire pages pass through livewire/update.
 */
beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    $this->withoutVite();
    Bus::fake([ValidateNewCloudServerJob::class]);
    Http::preventStrayRequests();

    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0, 'is_passkey_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create(['email_verified_at' => now()]);
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
});

function blockedAccountSignIn(string $account): void
{
    if ($account === 'cloud team without a plan') {
        config()->set('constants.coolify.self_hosted', false);
        config()->set('subscription.provider', 'stripe');
    } else {
        test()->team->update(['show_boarding' => true]);
    }

    test()->actingAs(test()->user);
    session(['currentTeam' => test()->team->fresh()]);
}

function blockedAccountHetznerToken(): CloudProviderToken
{
    return CloudProviderToken::factory()->create([
        'team_id' => test()->team->id,
        'provider' => 'hetzner',
        'token' => 'test-hetzner-api-token',
    ]);
}

/**
 * @return array<string, mixed>
 */
function blockedAccountHetznerServerForm(): array
{
    return [
        'teamId' => test()->team->id,
        'server_name' => 'first-server',
        'selected_location' => 'nbg1',
        'selected_image' => 15512617,
        'selected_server_type' => 'cx11',
        'private_key_id' => PrivateKey::factory()->create(['team_id' => test()->team->id])->id,
        'enable_ipv4' => true,
        'enable_ipv6' => true,
        'enable_backups' => false,
    ];
}

function blockedAccountFakeHetzner(int $createServerStatus = 201): void
{
    Http::fake([
        'https://api.hetzner.cloud/v1/server_types*' => Http::response([
            'server_types' => [],
            'meta' => ['pagination' => ['next_page' => null]],
        ], 200),
        'https://api.hetzner.cloud/v1/ssh_keys' => Http::response(['ssh_key' => ['id' => 123]], 201),
        'https://api.hetzner.cloud/v1/ssh_keys*' => Http::response([
            'ssh_keys' => [],
            'meta' => ['pagination' => ['next_page' => null]],
        ], 200),
        'https://api.hetzner.cloud/v1/servers' => Http::response($createServerStatus === 201
            ? ['server' => ['id' => 456, 'status' => 'initializing', 'public_net' => ['ipv4' => ['ip' => '203.0.113.10']]]]
            : ['error' => ['code' => 'server_error', 'message' => 'Hetzner is down']], $createServerStatus),
    ]);
}

dataset('blocked accounts', [
    'cloud team without a plan',
    'team in onboarding',
]);

test('a blocked account renames its passkey', function (string $account) {
    blockedAccountSignIn($account);
    $passkey = $this->user->passkeys()->create([
        'name' => 'Laptop',
        'credential_id' => 'credential-1',
        'credential' => ['aaguid' => '00000000-0000-0000-0000-000000000000'],
    ]);

    $this->patchJson("/profile/passkeys/{$passkey->id}", ['name' => 'Work laptop'])->assertSuccessful();

    expect($passkey->fresh()->name)->toBe('Work laptop');
})->with('blocked accounts');

test('a blocked account changes its interface on the Appearance page', function (string $account) {
    blockedAccountSignIn($account);

    $this->postJson('/profile/appearance/interface', ['interface' => 'svelte'])
        ->assertOk()
        ->assertJsonPath('interface', 'svelte');
})->with('blocked accounts');

test('a blocked account dismisses the release highlights', function (string $account) {
    config()->set('constants.coolify.version', '9.9.9');
    config()->set('announcements', ['9.9.9' => ['title' => 'Faster deploys', 'body' => 'Builds reuse layers.', 'items' => []]]);
    blockedAccountSignIn($account);

    $this->post('/shell/whats-new/announcement/dismiss')->assertNoContent();

    expect(UserChangelogRead::isReadByUser($this->user->id, 'announcement:9.9.9'))->toBeTrue();
})->with('blocked accounts');

test('a team in onboarding saves a cloud provider token and opens the server form of the token', function (string $ui) {
    blockedAccountSignIn('team in onboarding');
    Http::fake(['https://api.hetzner.cloud/v1/servers' => Http::response(['servers' => []], 200)]);

    $response = $this->post('/servers/new/hetzner/tokens', [
        'teamId' => $this->team->id,
        'token' => 'new-hetzner-api-token',
        'name' => 'My Hetzner',
    ]);

    $token = CloudProviderToken::query()->where('team_id', $this->team->id)->where('provider', 'hetzner')->sole();
    expect($token->token)->toBe('new-hetzner-api-token');
    $response->assertRedirect(route('server.create.token', ['type' => 'hetzner', 'token_uuid' => $token->uuid]));

    $this->get("/servers/new/hetzner/{$token->uuid}?ui={$ui}")->assertOk();
})->with(['livewire', 'svelte']);

test('a cloud server that a team in onboarding creates ends the onboarding', function () {
    blockedAccountSignIn('team in onboarding');
    $token = blockedAccountHetznerToken();
    blockedAccountFakeHetzner();

    $response = $this->postJson("/servers/new/hetzner/{$token->uuid}", blockedAccountHetznerServerForm());

    $server = Server::query()->where('team_id', $this->team->id)->where('hetzner_server_id', 456)->sole();
    $response->assertOk()->assertJsonPath('redirect', route('server.show', ['server_uuid' => $server->uuid], absolute: false));
    expect($this->team->fresh()->show_boarding)->toBeFalse();

    // The server page opens instead of the onboarding.
    $this->get(route('server.show', ['server_uuid' => $server->uuid]))->assertOk();
});

test('a cloud server that the provider does not create keeps the team in onboarding', function () {
    blockedAccountSignIn('team in onboarding');
    $token = blockedAccountHetznerToken();
    blockedAccountFakeHetzner(createServerStatus: 500);

    $this->postJson("/servers/new/hetzner/{$token->uuid}", blockedAccountHetznerServerForm())->assertOk();

    expect(Server::query()->where('team_id', $this->team->id)->exists())->toBeFalse()
        ->and($this->team->fresh()->show_boarding)->toBeTrue();
    $this->get(route('dashboard'))->assertRedirect(route('onboarding'));
});

test('a cloud team without a plan does not reach the new server pages', function () {
    blockedAccountSignIn('cloud team without a plan');
    $this->team->update(['show_boarding' => true]);
    $token = blockedAccountHetznerToken();
    Http::fake();

    $this->get("/servers/new/hetzner/{$token->uuid}")->assertRedirect(route('subscription.index'));
    $this->post('/servers/new/hetzner/tokens', ['teamId' => $this->team->id, 'token' => 'new-hetzner-api-token', 'name' => 'My Hetzner'])
        ->assertRedirect(route('subscription.index'));
    $this->postJson("/servers/new/hetzner/{$token->uuid}", blockedAccountHetznerServerForm())
        ->assertRedirect(route('subscription.index'));

    expect(CloudProviderToken::query()->where('team_id', $this->team->id)->count())->toBe(1)
        ->and(Server::query()->where('team_id', $this->team->id)->exists())->toBeFalse();
    Http::assertNothingSent();
});

test('a team in onboarding is redirected from pages outside the cloud server flow', function (string $path) {
    blockedAccountSignIn('team in onboarding');

    $this->get($path)->assertRedirect(route('onboarding'));
})->with([
    'dashboard' => ['/'],
    'servers' => ['/servers'],
    'new server' => ['/servers/new'],
    'manual server form' => ['/servers/new/manual'],
    'a path that only starts like profile' => ['/profiles'],
]);

test('a team in onboarding does not create a manual server from the new server page', function () {
    blockedAccountSignIn('team in onboarding');

    $this->postJson('/servers/new/manual', ['teamId' => $this->team->id, 'name' => 'manual', 'ip' => '203.0.113.20'])
        ->assertRedirect(route('onboarding'));

    expect(Server::query()->where('team_id', $this->team->id)->exists())->toBeFalse();
});
