<?php

use App\Actions\Fortify\ResetUserPassword;
use App\Auth\Oidc\OidcUser;
use App\Exceptions\OauthLoginException;
use App\Livewire\Team\InviteLink;
use App\Models\InstanceSettings;
use App\Models\OauthIdentity;
use App\Models\OauthSetting;
use App\Models\Team;
use App\Models\TeamInvitation;
use App\Models\User;
use App\Services\Auth\OauthLoginService;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Mail;
use Illuminate\Support\Facades\Password;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Once;
use Illuminate\Support\Str;
use Laravel\Socialite\Facades\Socialite;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], [
        'is_registration_enabled' => false,
        'smtp_enabled' => true,
        'smtp_from_address' => 'admin@example.com',
        'smtp_host' => 'coolify-mail',
        'smtp_port' => 1025,
    ]));
    Once::flush();
    Mail::fake();

    OauthSetting::create([
        'provider' => 'oidc',
        'enabled' => true,
        'client_id' => 'client-id',
        'client_secret' => 'client-secret',
        'base_url' => 'https://idp.example.com',
        'redirect_uri' => 'https://coolify.example.com/auth/oidc/callback',
        'allow_registration' => false,
    ]);

    $this->inviter = User::factory()->create(['email' => 'inviter@example.com']);
    $this->inviterTeam = $this->inviter->teams()->first();
});

function inviteByInviter(string $method = 'viaLink'): TeamInvitation
{
    test()->actingAs(test()->inviter);
    session(['currentTeam' => test()->inviterTeam]);
    Livewire::test(InviteLink::class)
        ->set('email', 'victim@example.com')
        ->set('role', 'member')
        ->call($method)
        ->assertDispatched('success');
    auth()->logout();
    session()->flush();

    return TeamInvitation::whereEmail('victim@example.com')->sole();
}

function redeemAndSetPassword(TeamInvitation $invitation, string $password): User
{
    parse_str((string) parse_url($invitation->link, PHP_URL_QUERY), $query);
    test()->post(route('auth.link.accept'), ['token' => $query['token']])->assertRedirect(route('dashboard'));

    $user = User::whereEmail('victim@example.com')->sole();
    $user->forceFill(['password' => Hash::make($password), 'force_password_reset' => false])->save();
    auth()->logout();
    session()->flush();

    return $user->refresh();
}

function signInWithOidcAsVictim()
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

it('refuses the first sso login of a used invitation account', function (string $method) {
    $user = redeemAndSetPassword(inviteByInviter($method), 'chosen-password');

    signInWithOidcAsVictim()->assertRedirect('/login');

    $this->assertGuest();
    expect(session('errors')->first())->toBe(__('auth.failed.oauth_invitation_account'))
        ->and(OauthIdentity::where('user_id', $user->id)->exists())->toBeFalse();
})->with(['viaLink', 'viaEmail']);

it('refuses the first github login of a used invitation account', function () {
    $user = redeemAndSetPassword(inviteByInviter(), 'chosen-password');
    $setting = OauthSetting::create(['provider' => 'github', 'client_id' => 'id', 'client_secret' => 'secret', 'enabled' => true]);

    expect(fn () => app(OauthLoginService::class)->login('github', (object) [
        'email' => 'victim@example.com',
        'name' => 'Victim',
        'id' => 'victim-github-id',
        'user' => [],
    ], $setting))->toThrow(OauthLoginException::class);

    $this->assertGuest();
    expect(OauthIdentity::where('user_id', $user->id)->exists())->toBeFalse();
});

it('links an unused invitation account and removes the temporary password', function () {
    $invitation = inviteByInviter();
    $user = User::whereEmail('victim@example.com')->sole();

    signInWithOidcAsVictim()->assertRedirect('/');

    $this->assertAuthenticatedAs($user);
    $user->refresh();
    expect($user->password)->toBeNull()
        ->and($user->created_by_invitation)->toBeFalse()
        ->and($user->force_password_reset)->toBeFalse()
        ->and($user->email_verified_at)->not->toBeNull()
        ->and(OauthIdentity::where('user_id', $user->id)->exists())->toBeTrue();

    auth()->logout();
    session()->flush();
    parse_str((string) parse_url($invitation->link, PHP_URL_QUERY), $query);
    $this->post(route('auth.link.accept'), ['token' => $query['token']])->assertRedirect(route('login'));
    $this->assertGuest();
});

it('links a used invitation account after the owner resets the password through email', function () {
    $user = redeemAndSetPassword(inviteByInviter(), 'chosen-password');

    app(ResetUserPassword::class)->reset($user, [
        'password' => 'Owner-Password-123!',
        'password_confirmation' => 'Owner-Password-123!',
    ]);

    signInWithOidcAsVictim()->assertRedirect('/');

    $this->assertAuthenticatedAs($user);
    expect(OauthIdentity::where('user_id', $user->id)->exists())->toBeTrue();
});

it('still links a password account that no invitation created', function () {
    $user = User::factory()->create(['email' => 'victim@example.com']);

    signInWithOidcAsVictim()->assertRedirect('/');

    $this->assertAuthenticatedAs($user);
    expect($user->refresh()->password)->not->toBeNull();
});

it('marks only accounts that an invitation creates', function () {
    inviteByInviter();

    expect(User::whereEmail('victim@example.com')->sole()->created_by_invitation)->toBeTrue()
        ->and($this->inviter->refresh()->created_by_invitation)->toBeFalse();
});

it('lets an instance admin allow the sso link of a used invitation account without email', function () {
    $user = redeemAndSetPassword(inviteByInviter(), 'chosen-password');
    $user->createToken('token', teamId: $user->teams()->first()->id);
    $user->forceFill(['two_factor_secret' => 'secret', 'two_factor_confirmed_at' => now()])->save();

    $this->artisan('user:allow-sso-link', ['email' => 'VICTIM@example.com', '--force' => true])->assertSuccessful();

    $user->refresh();
    expect($user->password)->toBeNull()
        ->and($user->created_by_invitation)->toBeFalse()
        ->and($user->two_factor_secret)->toBeNull()
        ->and($user->tokens()->count())->toBe(0);
    $this->post('/login', ['email' => 'victim@example.com', 'password' => 'chosen-password']);
    $this->assertGuest();

    signInWithOidcAsVictim()->assertRedirect('/');
    $this->assertAuthenticatedAs($user);
});

it('refuses to change an account that no invitation created', function () {
    $user = User::factory()->create(['email' => 'victim@example.com']);
    $passwordHash = $user->password;

    $this->artisan('user:allow-sso-link', ['email' => 'victim@example.com', '--force' => true])->assertFailed();

    expect($user->refresh()->password)->toBe($passwordHash);
});

it('backfills only accounts with a pending invitation password, not older password sign-ups without a verified email', function () {
    $pendingInvitation = User::factory()->create(['email' => 'pending@example.com', 'force_password_reset' => true, 'email_verified_at' => null]);
    $legacySignUp = User::factory()->create(['email' => 'victim@example.com', 'force_password_reset' => false, 'email_verified_at' => null]);
    Schema::table('users', fn (Blueprint $table) => $table->dropColumn('created_by_invitation'));

    (require database_path('migrations/2026_11_15_170000_add_created_by_invitation_to_users_table.php'))->up();

    expect($pendingInvitation->refresh()->created_by_invitation)->toBeTrue()
        ->and($legacySignUp->refresh()->created_by_invitation)->toBeFalse()
        ->and($this->inviter->refresh()->created_by_invitation)->toBeFalse();

    signInWithOidcAsVictim()->assertRedirect('/');
    $this->assertAuthenticatedAs($legacySignUp);
});

function plantAccessInPersonalTeamOf(User $user): array
{
    $personalTeam = $user->teams()->where('personal_team', true)->wherePivot('role', 'owner')->sole();
    TeamInvitation::create([
        'team_id' => $personalTeam->id,
        'uuid' => (string) Str::uuid(),
        'email' => 'inviter@example.com',
        'role' => 'owner',
        'link' => 'https://coolify.example.com/invitations/planted',
        'via' => 'link',
    ]);
    $plantedMember = User::factory()->create(['email' => 'planted@example.com']);
    $plantedMember->teams()->attach($personalTeam->id, ['role' => 'admin']);
    $plantedMember->createToken('planted', teamId: $personalTeam->id);

    return [$personalTeam, $plantedMember];
}

function plantSignInMethodsOn(User $user): void
{
    $user->createToken('planted', teamId: $user->teams()->where('personal_team', true)->wherePivot('role', 'owner')->sole()->id);
    $user->passkeys()->create([
        'name' => 'Planted laptop',
        'credential_id' => 'planted-credential-'.$user->id,
        'credential' => ['aaguid' => '00000000-0000-0000-0000-000000000000'],
    ]);
    $user->forceFill([
        'two_factor_secret' => encrypt('planted-secret'),
        'two_factor_recovery_codes' => encrypt(json_encode(['planted-code'])),
        'two_factor_confirmed_at' => now(),
    ])->save();
}

function resetPasswordThroughEmailLink(User $user): void
{
    $token = Password::broker(config('fortify.passwords'))->createToken($user);

    test()->post('/reset-password', [
        'email' => $user->email,
        'token' => $token,
        'password' => 'Owner-Password-123!',
        'password_confirmation' => 'Owner-Password-123!',
    ])->assertSessionHasNoErrors();
    auth()->logout();
    session()->flush();
}

function expectNoAccessLeftFromBeforeTheHandover(User $user, Team $personalTeam, User $plantedMember): void
{
    $user->refresh();
    expect($user->passkeys()->count())->toBe(0)
        ->and($user->two_factor_secret)->toBeNull()
        ->and($user->two_factor_confirmed_at)->toBeNull()
        ->and($user->tokens()->count())->toBe(0)
        ->and(TeamInvitation::where('team_id', $personalTeam->id)->exists())->toBeFalse()
        ->and($personalTeam->members()->pluck('users.id')->all())->toBe([$user->id])
        ->and($plantedMember->tokens()->where('team_id', $personalTeam->id)->count())->toBe(0);
}

it('removes the sign-in methods and team access that the inviter set up when the owner resets the password of an invitation account', function () {
    $user = redeemAndSetPassword(inviteByInviter(), 'chosen-password');
    plantSignInMethodsOn($user);
    [$personalTeam, $plantedMember] = plantAccessInPersonalTeamOf($user);

    resetPasswordThroughEmailLink($user);

    expectNoAccessLeftFromBeforeTheHandover($user, $personalTeam, $plantedMember);
    expect($user->created_by_invitation)->toBeFalse()
        ->and(Hash::check('Owner-Password-123!', $user->password))->toBeTrue();
});

it('keeps the passkeys, two-factor authentication, and team members on a password reset of an account that no invitation created', function () {
    $user = User::factory()->create(['email' => 'victim@example.com']);
    plantSignInMethodsOn($user);
    [$personalTeam, $member] = plantAccessInPersonalTeamOf($user);

    resetPasswordThroughEmailLink($user);

    $user->refresh();
    expect($user->passkeys()->count())->toBe(1)
        ->and($user->two_factor_confirmed_at)->not->toBeNull()
        ->and($personalTeam->members()->where('users.id', $member->id)->exists())->toBeTrue()
        ->and(TeamInvitation::where('team_id', $personalTeam->id)->exists())->toBeTrue();
});

it('removes the access that the inviter planted in the personal team when sso links an invitation account that left the team', function () {
    $invitation = inviteByInviter();
    parse_str((string) parse_url($invitation->link, PHP_URL_QUERY), $query);
    $this->post(route('auth.link.accept'), ['token' => $query['token']])->assertRedirect(route('dashboard'));
    auth()->logout();
    session()->flush();
    $user = User::whereEmail('victim@example.com')->sole();
    $user->teams()->detach($this->inviterTeam->id);
    $personalTeam = $user->teams()->where('personal_team', true)->wherePivot('role', 'owner')->sole();
    TeamInvitation::create([
        'team_id' => $personalTeam->id,
        'uuid' => (string) Str::uuid(),
        'email' => 'inviter@example.com',
        'role' => 'owner',
        'link' => 'https://coolify.example.com/invitations/planted',
        'via' => 'link',
    ]);

    signInWithOidcAsVictim()->assertRedirect('/');

    $this->assertAuthenticatedAs($user);
    expect(TeamInvitation::where('team_id', $personalTeam->id)->exists())->toBeFalse()
        ->and($personalTeam->members()->pluck('users.id')->all())->toBe([$user->id]);
});

it('removes the team access that the inviter planted when an instance admin allows the sso link', function () {
    $user = redeemAndSetPassword(inviteByInviter(), 'chosen-password');
    plantSignInMethodsOn($user);
    [$personalTeam, $plantedMember] = plantAccessInPersonalTeamOf($user);

    $this->artisan('user:allow-sso-link', ['email' => 'victim@example.com', '--force' => true])->assertSuccessful();

    expectNoAccessLeftFromBeforeTheHandover($user, $personalTeam, $plantedMember);
});
