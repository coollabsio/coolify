<?php

namespace App\Services\TrustedPublishers;

use App\Auth\Oidc\Exceptions\OidcException;
use App\Auth\Oidc\Exceptions\OidcJwksException;
use App\Auth\Oidc\Exceptions\OidcSigningKeyNotFoundException;
use App\Auth\Oidc\OidcTokenValidator;
use App\Enums\AccessLevel;
use App\Models\TrustedPublisher;
use App\Rules\SafeWebhookUrl;
use App\Services\Access\AccessResolver;
use App\Services\Access\Grant;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Laravel\Sanctum\NewAccessToken;
use Throwable;

/**
 * Exchanges an OIDC ID token of a CI provider for a short-lived API token of a matching trusted publisher.
 */
class TrustedPublisherTokenExchange
{
    public function __construct(private OidcTokenValidator $validator) {}

    /**
     * @throws TrustedPublisherException when no publisher accepts the token
     */
    public function exchange(string $idToken): NewAccessToken
    {
        $issuer = $this->unverifiedIssuer($idToken);

        // Only issuers that a publisher names are fetched, so a token cannot make Coolify call any other URL.
        $publishers = TrustedPublisher::query()->where('issuer', $issuer)->get();
        if ($publishers->isEmpty()) {
            throw new TrustedPublisherException('No trusted publisher matches this token.', 'unknown_issuer', $issuer);
        }

        $verifiedSubject = null;
        $error = null;
        foreach ($publishers->groupBy('audience') as $audience => $group) {
            try {
                $claims = $this->verify($idToken, $issuer, (string) $audience);
            } catch (OidcException $e) {
                $error = $e;

                continue;
            }
            $verifiedSubject = $claims['sub'];

            $publisher = $group->first(fn (TrustedPublisher $publisher) => $publisher->matches($claims));
            if ($publisher !== null) {
                $this->rejectReplay($issuer, $claims);

                return $this->issue($publisher, $claims);
            }
        }

        // The subject is verified, so the audit log can show it: users copy it into the publisher.
        throw $verifiedSubject !== null
            ? new TrustedPublisherException('No trusted publisher matches this token.', 'no_matching_publisher', $issuer, "Verified subject: {$verifiedSubject}")
            : new TrustedPublisherException('The ID token is not valid for a trusted publisher of this issuer.', 'invalid_token', $issuer, $error?->getMessage());
    }

    private function unverifiedIssuer(string $idToken): string
    {
        $segments = explode('.', $idToken);
        $payload = count($segments) === 3 ? json_decode((string) base64_decode(strtr($segments[1], '-_', '+/'), true), true) : null;
        $issuer = is_array($payload) ? ($payload['iss'] ?? null) : null;

        if (! is_string($issuer) || $issuer === '') {
            throw new TrustedPublisherException('The ID token is malformed.', 'malformed_token');
        }

        return $issuer;
    }

    /**
     * @return array<string, mixed>
     */
    private function verify(string $idToken, string $issuer, string $audience): array
    {
        foreach ([false, true] as $forceRefresh) {
            try {
                return $this->validator->validateForIssuer($idToken, $issuer, $this->jwks($issuer, $forceRefresh), $audience);
            } catch (OidcSigningKeyNotFoundException $e) {
                if ($forceRefresh) {
                    throw $e;
                }
            }
        }

        throw new OidcSigningKeyNotFoundException('No matching JWKS key found for the ID token.');
    }

    /**
     * The signing keys of the issuer. CI providers publish only a short discovery document (no login endpoints),
     * so this reads just `issuer` and `jwks_uri` from it.
     *
     * @return array<string, mixed>
     */
    private function jwks(string $issuer, bool $forceRefresh): array
    {
        $cacheKey = 'trusted-publisher:jwks:'.hash('sha256', $issuer);
        // A short cooldown stops a flood of upstream requests when many tokens name an unknown key.
        if ($forceRefresh && Cache::add($cacheKey.':refresh', true, 60)) {
            Cache::forget($cacheKey);
        }

        return Cache::remember($cacheKey, 3600, function () use ($issuer): array {
            $configuration = $this->fetchJson(rtrim($issuer, '/').'/.well-known/openid-configuration');
            if (($configuration['issuer'] ?? null) !== $issuer || ! is_string($configuration['jwks_uri'] ?? null)) {
                throw new OidcJwksException('The discovery document does not match the issuer.');
            }

            $jwks = $this->fetchJson($configuration['jwks_uri']);
            if (! is_array($jwks['keys'] ?? null)) {
                throw new OidcJwksException('The JWKS document has no keys.');
            }

            return $jwks;
        });
    }

    /**
     * @return array<string, mixed>
     */
    private function fetchJson(string $url): array
    {
        try {
            if (parse_url($url, PHP_URL_SCHEME) !== 'https') {
                throw new OidcJwksException('Only HTTPS URLs are allowed.');
            }
            // Pins the checked addresses and does not follow redirects. Any team member can name an issuer, so a private
            // address is allowed only when an instance admin allow-lists it in `Allowed internal targets`.
            $options = SafeWebhookUrl::httpClientOptions($url);
            $response = Http::withOptions($options)->timeout(10)->acceptJson()->get($url);
        } catch (OidcJwksException $e) {
            throw $e;
        } catch (Throwable $e) {
            throw new OidcJwksException("Failed to fetch {$url}: {$e->getMessage()}", previous: $e);
        }

        if ($response->failed() || ! is_array($response->json())) {
            throw new OidcJwksException("{$url} returned HTTP {$response->status()} or invalid JSON.");
        }

        return $response->json();
    }

    /**
     * An ID token can be exchanged only once.
     *
     * @param  array<string, mixed>  $claims
     */
    private function rejectReplay(string $issuer, array $claims): void
    {
        $jti = $claims['jti'] ?? null;
        if (! is_string($jti) || $jti === '') {
            throw new TrustedPublisherException('The ID token has no jti claim.', 'missing_jti', $issuer);
        }

        $ttl = max(60, (int) $claims['exp'] - time() + 120);
        if (! Cache::add('trusted-publisher:jti:'.hash('sha256', $issuer.'|'.$jti), true, $ttl)) {
            throw new TrustedPublisherException('The ID token was already exchanged.', 'replayed_token', $issuer);
        }
    }

    /**
     * @param  array<string, mixed>  $claims
     */
    private function issue(TrustedPublisher $publisher, array $claims): NewAccessToken
    {
        $user = $publisher->user;
        $teamId = $publisher->team_id;
        $abilities = array_values(array_intersect($publisher->abilities ?? [], TrustedPublisher::ABILITIES));
        $levels = AccessLevel::parseMany($abilities);
        $grants = $publisher->scopes === null
            ? [Grant::team($levels)]
            : array_map(fn (Grant $scope) => new Grant($scope->scope, $scope->uuid, $levels), Grant::listFrom($publisher->scopes));

        // The token never has more access than its owner has now, also when the owner lost access after creating the publisher.
        $ownerHoldsAccess = $user !== null
            && $abilities !== []
            && (! in_array('write:sensitive', $abilities, true) || $user->isAdminOfTeam($teamId))
            && app(AccessResolver::class)->userHolds($user, $teamId, $grants);
        if (! $ownerHoldsAccess) {
            throw new TrustedPublisherException('The owner of the trusted publisher no longer has this access.', 'owner_lacks_access', $publisher->issuer);
        }

        $token = DB::transaction(function () use ($publisher, $user, $abilities, $teamId): NewAccessToken {
            $publisher->tokens()->where('expires_at', '<', now())->delete();

            $token = $user->createToken("{$publisher->name} (OIDC)", $abilities, now()->addMinutes($publisher->token_ttl_minutes), $teamId);
            $token->accessToken->forceFill(['scopes' => $publisher->scopes, 'trusted_publisher_id' => $publisher->id])->save();
            $publisher->forceFill(['last_used_at' => now()])->save();

            return $token;
        });

        auditLog('api.trusted_publisher.token_issued', [
            'team_id' => $teamId,
            'trusted_publisher_uuid' => $publisher->uuid,
            'trusted_publisher_name' => $publisher->name,
            'owner_user_id' => $user->id,
            'subject' => $claims['sub'],
            'repository' => $claims['repository'] ?? $claims['project_path'] ?? null,
            'run_id' => $claims['run_id'] ?? $claims['pipeline_id'] ?? null,
            'abilities' => $abilities,
            'expires_at' => $token->accessToken->expires_at?->toIso8601String(),
        ]);

        return $token;
    }
}
