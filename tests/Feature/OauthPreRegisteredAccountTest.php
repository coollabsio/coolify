<?php

use App\Auth\Oidc\OidcUser;
use App\Models\InstanceSettings;
use App\Models\OauthIdentity;
use App\Models\OauthSetting;
use App\Models\TeamInvitation;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Once;
use Illuminate\Support\Str;
use Laravel\Socialite\Facades\Socialite;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], ['is_registration_enabled' => true]));
    Once::flush();
    Queue::fake();

    OauthSetting::create([
        'provider' => 'oidc',
        'enabled' => true,
        'client_id' => 'client-id',
        'client_secret' => 'client-secret',
        'base_url' => 'https://idp.example.com',
        'redirect_uri' => 'https://coolify.example.com/auth/oidc/callback',
        'allow_registration' => false,
    ]);

    User::factory()->create(['id' => 0, 'email' => 'root@example.com']);
});

function registerVictimAddressWithPassword(): User
{
    test()->post('/register', [
        'name' => 'Registrant',
        'email' => 'victim@example.com',
        'password' => 'Registrant-Password-123!',
        'password_confirmation' => 'Registrant-Password-123!',
    ])->assertRedirect();
    auth()->logout();
    session()->flush();

    return User::whereEmail('victim@example.com')->sole();
}

function ownerOfVictimAddressSignsInWithOidc()
{
    $oidcUser = (new OidcUser)->setIdTokenClaims($idToken = [
        'iss' => 'https://idp.example.com',
        'sub' => 'victim-subject',
        'email' => 'victim@example.com',
        'email_verified' => true,
        'name' => 'Victim',
    ])->setRaw($idToken)->map(['id' => 'victim-subject', 'name' => 'Victim', 'email' => 'victim@example.com']);

    $provider = Mockery::mock();
    $provider->shouldReceive('setConfig')->andReturnSelf();
    $provider->shouldReceive('user')->andReturn($oidcUser);
    Socialite::shouldReceive('driver')->with('oidc')->andReturn($provider);

    return test()->from('/login')->get(route('auth.callback', 'oidc'));
}

it('does not mark the email address of a password registration as verified', function (bool $selfHosted) {
    config()->set('constants.coolify.self_hosted', $selfHosted);

    expect(registerVictimAddressWithPassword()->email_verified_at)->toBeNull();
})->with(['self-hosted' => true, 'cloud' => false]);

it('removes what the registrant set up when the owner of the email address links the first sso identity', function () {
    $user = registerVictimAddressWithPassword();
    $personalTeam = $user->teams()->sole();
    $user->createToken('registrant', teamId: $personalTeam->id);
    $user->passkeys()->create([
        'name' => 'Registrant laptop',
        'credential_id' => 'registrant-credential',
        'credential' => ['aaguid' => '00000000-0000-0000-0000-000000000000'],
    ]);
    $secondAccount = User::factory()->create(['email' => 'second@example.com']);
    $secondAccount->teams()->attach($personalTeam->id, ['role' => 'admin']);
    TeamInvitation::create([
        'team_id' => $personalTeam->id,
        'uuid' => (string) Str::uuid(),
        'email' => 'third@example.com',
        'role' => 'admin',
        'link' => 'https://coolify.example.com/invitations/planted',
        'via' => 'link',
    ]);

    ownerOfVictimAddressSignsInWithOidc()->assertRedirect('/');

    $this->assertAuthenticatedAs($user);
    $user->refresh();
    expect(OauthIdentity::where('user_id', $user->id)->exists())->toBeTrue()
        ->and($user->password)->toBeNull()
        ->and($user->email_verified_at)->not->toBeNull()
        ->and($user->passkeys()->count())->toBe(0)
        ->and($user->tokens()->count())->toBe(0)
        ->and($personalTeam->members()->pluck('users.id')->all())->toBe([$user->id])
        ->and(TeamInvitation::where('team_id', $personalTeam->id)->exists())->toBeFalse();

    auth()->logout();
    session()->flush();
    $this->post('/login', ['email' => 'victim@example.com', 'password' => 'Registrant-Password-123!']);
    $this->assertGuest();
});

it('keeps the password of an account with a verified email address when sso links it', function () {
    $user = User::factory()->create(['email' => 'victim@example.com']);

    ownerOfVictimAddressSignsInWithOidc()->assertRedirect('/');

    $this->assertAuthenticatedAs($user);
    expect($user->refresh()->password)->not->toBeNull();
});
