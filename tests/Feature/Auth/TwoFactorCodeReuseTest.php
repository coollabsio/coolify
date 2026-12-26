<?php

use App\Models\AuditEvent;
use App\Models\InstanceSettings;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use PragmaRX\Google2FA\Google2FA;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    // The library reads time() directly. A fixed time step keeps a code valid when a step ends during the test.
    app()->instance(Google2FA::class, new class extends Google2FA
    {
        public function getTimestamp(): int
        {
            return 60_000_000;
        }
    });
    $this->secret = app(Google2FA::class)->generateSecretKey();
    $this->user = User::factory()->create();
    $this->user->forceFill([
        'two_factor_secret' => encrypt($this->secret),
        'two_factor_recovery_codes' => encrypt(json_encode(['recovery-code'])),
        'two_factor_confirmed_at' => now(),
    ])->save();
});

function answerTwoFactorChallenge(User $user, string $code): bool
{
    auth()->logout();
    test()->flushSession();
    test()->post('/login', ['email' => $user->email, 'password' => 'password'])->assertRedirect('/two-factor-challenge');
    test()->post('/two-factor-challenge', ['code' => $code]);

    return auth()->check();
}

it('accepts an authenticator code once', function (int $stepOffset) {
    $engine = app(Google2FA::class);
    $code = $engine->oathTotp($this->secret, $engine->getTimestamp() + $stepOffset);

    expect(answerTwoFactorChallenge($this->user, $code))->toBeTrue()
        ->and(answerTwoFactorChallenge($this->user, $code))->toBeFalse();
})->with(['of the previous step' => -1, 'of the current step' => 0, 'of the next step' => 1]);

it('refuses an old code', function () {
    $engine = app(Google2FA::class);

    expect(answerTwoFactorChallenge($this->user, $engine->oathTotp($this->secret, $engine->getTimestamp() - 5)))->toBeFalse();
});

it('writes an audit event for a wrong code', function () {
    answerTwoFactorChallenge($this->user, 'wrong');

    expect(AuditEvent::query()->where('event', 'auth.user.two_factor_failed')->sole()->actor_id)->toBe($this->user->id);
});
