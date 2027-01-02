<?php

namespace App\Services\Auth;

use Illuminate\Contracts\Cache\Repository;
use Laravel\Fortify\TwoFactorAuthenticationProvider;
use PragmaRX\Google2FA\Google2FA;

/**
 * Accepts each authenticator code once. It remembers the time step that the code belongs to.
 */
class SingleUseTwoFactorProvider extends TwoFactorAuthenticationProvider
{
    public function __construct(Google2FA $engine, private readonly Repository $usedCodes)
    {
        parent::__construct($engine, $usedCodes);
    }

    /**
     * @param  string  $secret
     * @param  string  $code
     */
    public function verify($secret, $code): bool
    {
        if (is_int($window = config('fortify-options.two-factor-authentication.window'))) {
            $this->engine->setWindow($window);
        }

        // With an older time step to compare, the library returns the step of the code instead of true.
        $step = $this->engine->verifyKeyNewer($secret, $code, 0);
        if ($step === false) {
            return false;
        }

        $stepsUntilExpired = 2 * $this->engine->getWindow() + 2;

        return $this->usedCodes->add(
            'two-factor-code:'.hash('sha256', "{$secret}|{$step}"),
            true,
            $stepsUntilExpired * $this->engine->getKeyRegeneration(),
        );
    }
}
