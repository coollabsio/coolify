<?php

use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Hash;
use Laravel\Fortify\Contracts\TwoFactorAuthenticationProvider;
use PragmaRX\Google2FA\Google2FA;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::forceCreate(['id' => 0]);

    $this->secret = app(TwoFactorAuthenticationProvider::class)->generateSecretKey();
    $this->user = User::factory()->create(['password' => Hash::make('old-password')]);
    $this->user->forceFill([
        'two_factor_secret' => encrypt($this->secret),
        'two_factor_recovery_codes' => encrypt(json_encode(['recovery-code'])),
        'two_factor_confirmed_at' => now(),
    ])->save();
    $team = Team::factory()->create(['show_boarding' => false]);
    $team->members()->attach($this->user->id, ['role' => 'owner']);

    $this->openChallenge = fn () => $this
        ->post('/login', ['email' => $this->user->email, 'password' => 'old-password'])
        ->assertRedirect(route('two-factor.login'))
        ->assertSessionHas('login.id', $this->user->id);
    $this->code = fn () => app(Google2FA::class)->getCurrentOtp($this->secret);
});

it('completes a two-factor challenge while the password is unchanged', function () {
    ($this->openChallenge)();

    $this->post('/two-factor-challenge', ['code' => ($this->code)()])->assertRedirect();

    $this->assertAuthenticatedAs($this->user);
});

it('ends a pending two-factor challenge when the password changes', function () {
    ($this->openChallenge)();

    $this->user->fresh()->update(['password' => Hash::make('new-password')]);

    $this->post('/two-factor-challenge', ['code' => ($this->code)()])
        ->assertSessionMissing('login.id');
    $this->assertGuest();
    $this->get('/two-factor-challenge')->assertRedirect(route('login'));
});

it('keeps the recovery code of a two-factor challenge that a password change ended', function () {
    ($this->openChallenge)();

    $this->user->fresh()->update(['password' => Hash::make('new-password')]);

    $this->post('/two-factor-challenge', ['recovery_code' => 'recovery-code']);

    $this->assertGuest();
    expect($this->user->fresh()->recoveryCodes())->toBe(['recovery-code']);
});
