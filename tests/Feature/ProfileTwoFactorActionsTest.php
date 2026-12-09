<?php

use App\Livewire\Profile\Index as ProfileIndex;
use App\Models\InstanceSettings;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Laravel\Fortify\Contracts\TwoFactorAuthenticationProvider;
use Livewire\Livewire;
use PragmaRX\Google2FA\Google2FA;

uses(RefreshDatabase::class);

/**
 * Profile > Two-factor authentication. Each button asks for the password in a confirmation modal, and the
 * Livewire action checks it: the same rule as the password.confirm middleware of the Fortify 2FA routes.
 */
beforeEach(function () {
    InstanceSettings::query()->forceCreate(['id' => 0]);
});

function twoFactorUser(bool $enabled): User
{
    $user = User::factory()->create(['name' => 'Two Factor User', 'password' => bcrypt('correct-password')]);
    if ($enabled) {
        $user->forceFill([
            'two_factor_secret' => encrypt(app(TwoFactorAuthenticationProvider::class)->generateSecretKey()),
            'two_factor_recovery_codes' => encrypt(json_encode(['old-code-1', 'old-code-2'])),
            'two_factor_confirmed_at' => now(),
        ])->save();
    }
    test()->actingAs($user);

    return $user;
}

/** @return array{secret: ?string, codes: ?string, confirmed: mixed} */
function twoFactorState(User $user): array
{
    $user->refresh();

    return [
        'secret' => $user->two_factor_secret,
        'codes' => $user->two_factor_recovery_codes,
        'confirmed' => $user->two_factor_confirmed_at,
    ];
}

dataset('two-factor actions', [
    'configure' => ['enableTwoFactor', false, 'two-factor-authentication-enabled',
        fn (array $before, User $user) => expect($user->two_factor_secret)->not->toBeNull()
            ->and($user->two_factor_confirmed_at)->toBeNull()],
    'disable' => ['disableTwoFactor', true, 'two-factor-authentication-disabled',
        fn (array $before, User $user) => expect($user->two_factor_secret)->toBeNull()
            ->and($user->two_factor_recovery_codes)->toBeNull()
            ->and($user->two_factor_confirmed_at)->toBeNull()],
    'regenerate recovery codes' => ['regenerateRecoveryCodes', true, 'recovery-codes-generated',
        fn (array $before, User $user) => expect(json_decode(decrypt($user->two_factor_recovery_codes), true))
            ->toHaveCount(8)->not->toContain('old-code-1')
            ->and($user->two_factor_secret)->toBe($before['secret'])],
]);

it('changes 2fa with the right password, and confirms the password for the session', function (string $action, bool $enabled, string $status, Closure $expectChange) {
    $user = twoFactorUser($enabled);
    $before = twoFactorState($user);

    Livewire::test(ProfileIndex::class)
        ->call($action, 'correct-password')
        ->assertRedirect(route('profile'));

    $expectChange($before, $user->refresh());
    expect(session('status'))->toBe($status)
        ->and(session('auth.password_confirmed_at'))->toBeInt();
})->with('two-factor actions');

it('does not change 2fa without the right password', function (string $action, bool $enabled, string $status, Closure $expectChange, mixed $password) {
    $user = twoFactorUser($enabled);
    $before = twoFactorState($user);

    Livewire::test(ProfileIndex::class)
        ->call($action, $password)
        ->assertNoRedirect()
        ->assertHasErrors('password');

    expect(twoFactorState($user))->toBe($before)
        ->and(session('auth.password_confirmed_at'))->toBeNull();
})->with('two-factor actions')->with([
    'wrong password' => 'wrong-password',
    'no password' => '',
]);

it('asks for the password also when two-step confirmation is off for the instance', function (string $action, bool $enabled, string $status, Closure $expectChange) {
    InstanceSettings::query()->whereKey(0)->update(['disable_two_step_confirmation' => true]);
    $user = twoFactorUser($enabled);
    $before = twoFactorState($user);

    Livewire::test(ProfileIndex::class)->call($action, '')->assertHasErrors('password');

    expect(twoFactorState($user))->toBe($before);
})->with('two-factor actions');

it('skips the password after a recent password confirmation', function (string $action, bool $enabled, string $status, Closure $expectChange) {
    $user = twoFactorUser($enabled);
    $before = twoFactorState($user);
    session(['auth.password_confirmed_at' => time() - 60]);

    Livewire::test(ProfileIndex::class)->call($action, '')->assertRedirect(route('profile'));

    $expectChange($before, $user->refresh());
})->with('two-factor actions');

it('finishes the 2fa setup without a second password prompt after configure', function () {
    $user = twoFactorUser(false);
    Livewire::test(ProfileIndex::class)->call('enableTwoFactor', 'correct-password');
    $secret = decrypt($user->two_factor_secret);
    $otp = (new Google2FA)->getCurrentOtp($secret);

    $this->post('/user/confirmed-two-factor-authentication', ['code' => $otp])
        ->assertRedirect()
        ->assertSessionHas('status', 'two-factor-authentication-confirmed');

    expect($user->refresh()->two_factor_confirmed_at)->not->toBeNull();
});
