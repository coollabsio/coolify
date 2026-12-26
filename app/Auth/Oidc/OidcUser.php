<?php

namespace App\Auth\Oidc;

use Laravel\Socialite\Two\User as SocialiteUser;

class OidcUser extends SocialiteUser
{
    public ?string $issuer = null;

    public ?string $subject = null;

    public bool $emailVerified = false;

    /**
     * @var array<string, mixed>
     */
    public array $idTokenClaims = [];

    /**
     * @param  array<string, mixed>  $claims
     * @param  array<string, mixed>  $userinfo
     */
    public function setIdTokenClaims(array $claims, array $userinfo = []): self
    {
        $this->idTokenClaims = $claims;
        $this->issuer = is_string($claims['iss'] ?? null) ? $claims['iss'] : null;
        $this->subject = is_string($claims['sub'] ?? null) ? $claims['sub'] : null;
        $this->emailVerified = self::isEmailVerified($claims, $userinfo);

        return $this;
    }

    /**
     * Only the source of the address can verify it. The address of the ID token has priority. The userinfo endpoint
     * can verify it for the same user and the same address.
     *
     * @param  array<string, mixed>  $claims
     * @param  array<string, mixed>  $userinfo
     */
    private static function isEmailVerified(array $claims, array $userinfo): bool
    {
        $email = $claims['email'] ?? null;
        $verifiedByUserinfo = isset($userinfo['sub']) && $userinfo['sub'] === ($claims['sub'] ?? null) && self::claimsVerifyEmail($userinfo);
        if ($email === null) {
            return $verifiedByUserinfo;
        }

        return self::claimsVerifyEmail($claims)
            || ($verifiedByUserinfo && is_string($email) && is_string($userinfo['email'] ?? null) && strcasecmp($email, $userinfo['email']) === 0);
    }

    /**
     * Microsoft Entra ID never sends email_verified. Its optional xms_edov
     * claim ("email domain owner verified") is the documented replacement.
     *
     * @param  array<string, mixed>  $claims
     */
    private static function claimsVerifyEmail(array $claims): bool
    {
        return ($claims['email_verified'] ?? null) === true || ($claims['xms_edov'] ?? null) === true;
    }
}
