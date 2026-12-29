<?php

use App\Models\InstanceSettings;
use App\Models\OauthIdentity;
use App\Models\PersonalAccessToken;
use App\Models\TeamInvitation;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Password;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));
});

it('clears the forced password reset of an invited user who resets the password', function () {
    $user = User::factory()->create([
        'email' => 'invitee@example.com',
        'email_verified_at' => null,
        'force_password_reset' => true,
    ]);

    $this->post(route('password.update'), [
        'token' => Password::createToken($user),
        'email' => $user->email,
        'password' => 'Own-Passw0rd!',
        'password_confirmation' => 'Own-Passw0rd!',
    ])->assertSessionHasNoErrors();

    $user->refresh();
    expect(Hash::check('Own-Passw0rd!', $user->password))->toBeTrue()
        ->and($user->force_password_reset)->toBeFalse()
        ->and($user->isUnusedInvitedAccount())->toBeFalse();
});

/**
 * Gives the account a passkey, two-factor authentication, an API token, a pending invitation, and
 * a second member in its personal team.
 */
function setUpEveryAccessPathOf(User $user): void
{
    $personalTeam = $user->teams()->sole();
    $user->passkeys()->create([
        'name' => 'Laptop',
        'credential_id' => 'laptop-credential',
        'credential' => ['aaguid' => '00000000-0000-0000-0000-000000000000'],
    ]);
    $user->forceFill([
        'two_factor_secret' => encrypt('secret'),
        'two_factor_recovery_codes' => encrypt('[]'),
        'two_factor_confirmed_at' => now(),
    ])->save();
    $user->createToken('automation', teamId: $personalTeam->id);
    $secondMember = User::factory()->create(['email' => 'second@example.com']);
    $secondMember->teams()->attach($personalTeam->id, ['role' => 'admin']);
    $secondMember->createToken('second', teamId: $personalTeam->id);
    TeamInvitation::create([
        'team_id' => $personalTeam->id,
        'uuid' => (string) Str::uuid(),
        'email' => 'third@example.com',
        'role' => 'admin',
        'link' => 'https://coolify.example.com/invitations/pending',
        'via' => 'link',
    ]);
}

/**
 * @return array{passkeys: int, two_factor: bool, tokens: int, members: list<string>, invitations: int}
 */
function accessPathsOf(User $user): array
{
    $user->refresh();
    $personalTeam = $user->teams()->sole();

    return [
        'passkeys' => $user->passkeys()->count(),
        'two_factor' => $user->hasEnabledTwoFactorAuthentication(),
        'tokens' => PersonalAccessToken::where('team_id', $personalTeam->id)->count(),
        'members' => $personalTeam->members()->orderBy('users.id')->pluck('email')->all(),
        'invitations' => TeamInvitation::where('team_id', $personalTeam->id)->count(),
    ];
}

function resetPasswordThroughEmail(User $user, ?string $token = null): void
{
    test()->post(route('password.update'), [
        'token' => $token ?? Password::createToken($user),
        'email' => $user->email,
        'password' => 'Own-Passw0rd!',
        'password_confirmation' => 'Own-Passw0rd!',
    ])->assertSessionHasNoErrors()->assertRedirect(route('login'));
}

it('leaves only the new password as a way into a registered account whose email address was never verified', function () {
    InstanceSettings::findOrFail(0)->update(['is_registration_enabled' => true]);
    User::factory()->create(['id' => 0, 'email' => 'root@example.com']);
    $this->post('/register', [
        'name' => 'Registrant',
        'email' => 'owner@example.com',
        'password' => 'Earlier-Passw0rd!',
        'password_confirmation' => 'Earlier-Passw0rd!',
    ])->assertRedirect();
    auth()->logout();
    session()->flush();
    $user = User::whereEmail('owner@example.com')->sole();
    setUpEveryAccessPathOf($user);

    resetPasswordThroughEmail($user);

    expect(accessPathsOf($user))->toBe([
        'passkeys' => 0,
        'two_factor' => false,
        'tokens' => 0,
        'members' => ['owner@example.com'],
        'invitations' => 0,
    ])->and($user->hasVerifiedEmail())->toBeTrue()
        ->and(Hash::check('Own-Passw0rd!', $user->password))->toBeTrue();
});

it('keeps the access setup of an account on a password reset', function (array $attributes, bool $usesSso) {
    $user = User::factory()->create(['email' => 'owner@example.com', ...$attributes]);
    if ($usesSso) {
        OauthIdentity::create([
            'user_id' => $user->id,
            'provider' => 'oidc',
            'issuer' => 'https://idp.example.com',
            'provider_user_id' => 'owner-subject',
            'email' => $user->email,
        ]);
    }
    setUpEveryAccessPathOf($user);

    resetPasswordThroughEmail($user);

    expect(accessPathsOf($user))->toBe([
        'passkeys' => 1,
        'two_factor' => true,
        'tokens' => 2,
        'members' => ['owner@example.com', 'second@example.com'],
        'invitations' => 1,
    ]);
})->with([
    'verified email address' => [[], false],
    'root user without a verified email address' => [['id' => 0, 'email_verified_at' => null], false],
    'account that SSO created' => [['email_verified_at' => null], true],
]);

it('keeps what the owner sets up after the first password reset', function () {
    $user = User::factory()->create(['email' => 'owner@example.com', 'email_verified_at' => null]);
    resetPasswordThroughEmail($user);
    setUpEveryAccessPathOf($user);

    resetPasswordThroughEmail($user);

    expect(accessPathsOf($user)['passkeys'])->toBe(1)
        ->and(accessPathsOf($user)['members'])->toBe(['owner@example.com', 'second@example.com']);
});

it('leaves the personal team when another member took the owner role', function () {
    $user = User::factory()->create(['email' => 'owner@example.com', 'email_verified_at' => null]);
    setUpEveryAccessPathOf($user);
    $personalTeam = $user->teams()->sole();
    $secondMember = User::whereEmail('second@example.com')->sole();
    $secondMember->teams()->updateExistingPivot($personalTeam->id, ['role' => 'owner']);
    $user->teams()->updateExistingPivot($personalTeam->id, ['role' => 'admin']);

    resetPasswordThroughEmail($user);
    $this->post('/login', ['email' => $user->email, 'password' => 'Own-Passw0rd!']);

    $this->assertAuthenticatedAs($user);
    $ownTeam = $user->refresh()->teams()->sole();
    expect($ownTeam->is($personalTeam))->toBeFalse()
        ->and($ownTeam->pivot->role)->toBe('owner')
        ->and($ownTeam->members()->pluck('email')->all())->toBe(['owner@example.com']);
});

it('removes the earlier access when the account left its personal team and joined it again', function () {
    $user = User::factory()->create(['email' => 'owner@example.com', 'email_verified_at' => null]);
    setUpEveryAccessPathOf($user);
    $personalTeam = $user->teams()->sole();
    $secondMember = User::whereEmail('second@example.com')->sole();
    $secondMember->teams()->updateExistingPivot($personalTeam->id, ['role' => 'owner']);
    $user->teams()->detach($personalTeam->id);
    $user->teams()->attach($personalTeam->id, ['role' => 'owner']);

    resetPasswordThroughEmail($user);

    expect(accessPathsOf($user))->toBe([
        'passkeys' => 0,
        'two_factor' => false,
        'tokens' => 0,
        'members' => ['owner@example.com'],
        'invitations' => 0,
    ])->and($user->teams()->sole()->is($personalTeam))->toBeTrue();
});

it('does not change the personal team of another user', function (string $role) {
    $colleague = User::factory()->create(['email' => 'colleague@example.com']);
    $colleagueTeam = $colleague->teams()->sole();
    $colleague->createToken('colleague', teamId: $colleagueTeam->id);
    $user = User::factory()->create(['email' => 'owner@example.com', 'email_verified_at' => null]);
    $user->teams()->attach($colleagueTeam->id, ['role' => $role]);

    resetPasswordThroughEmail($user);

    expect($colleagueTeam->members()->orderBy('users.id')->get()->pluck('pivot.role', 'email')->all())->toBe([
        'colleague@example.com' => 'owner',
        'owner@example.com' => $role,
    ])->and($colleague->tokens()->count())->toBe(1);
})->with(['member', 'admin', 'owner']);

it('keeps the old password when the reset fails and removes the earlier access on a retry with the same link', function () {
    $user = User::factory()->create(['email' => 'owner@example.com', 'email_verified_at' => null]);
    setUpEveryAccessPathOf($user);
    $originalPasswordHash = $user->refresh()->password;
    $token = Password::createToken($user);
    $fails = true;
    TeamInvitation::getConnectionResolver()->connection()->beforeExecuting(function (string $query) use (&$fails): void {
        if ($fails && str_starts_with($query, 'delete from "team_invitations"')) {
            throw new RuntimeException('Database error');
        }
    });

    $this->post(route('password.update'), [
        'token' => $token,
        'email' => $user->email,
        'password' => 'Own-Passw0rd!',
        'password_confirmation' => 'Own-Passw0rd!',
    ])->assertServerError();
    expect($user->refresh()->password)->toBe($originalPasswordHash);
    $fails = false;
    resetPasswordThroughEmail($user, $token);

    expect(accessPathsOf($user))->toBe([
        'passkeys' => 0,
        'two_factor' => false,
        'tokens' => 0,
        'members' => ['owner@example.com'],
        'invitations' => 0,
    ])->and(Hash::check('Own-Passw0rd!', $user->password))->toBeTrue();
});
