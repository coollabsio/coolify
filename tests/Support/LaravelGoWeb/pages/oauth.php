<?php

use Firebase\JWT\JWT;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

const LARAVEL_GO_WEB_ISSUER = 'https://sso.example.com/realm';

function providerSetting(string $provider, array $values = []): void
{
    // Both runs store the same encrypted text.
    static $secret = null;
    $secret ??= Crypt::encryptString('client secret/+');
    $needs = ['azure' => ['tenant' => 'contoso.example'], 'authentik' => ['base_url' => 'https://auth.example.com/'], 'clerk' => ['base_url' => 'https://clerk.example.com'],
        'zitadel' => ['base_url' => 'https://zitadel.example.com'], 'oidc' => ['base_url' => LARAVEL_GO_WEB_ISSUER.'/']];
    DB::table('oauth_settings')->updateOrInsert(['provider' => $provider], ['enabled' => true, 'client_id' => 'client~1 &', 'client_secret' => $secret, ...($needs[$provider] ?? []), ...$values]);
}

/** Opens the page of the provider and returns the query that the browser sends to it. */
function openProvider(LaravelGoWebBrowser $browser, string $provider): array
{
    $reply = $browser->get("/auth/$provider/redirect");
    parse_str((string) parse_url((string) $reply->location(), PHP_URL_QUERY), $query);
    $flow = $browser->lab->rawSession($browser->sessionId())['oidc'] ?? [];
    $browser->random(['state', 'nonce', 'code_challenge', 'code_verifier']);
    $browser->log[] = [...$query, 'code_verifier' => $flow['code_verifier'][$query['state'] ?? '']['value'] ?? null];

    return $query;
}

/** The user that a provider reports, with the address and the id 4711. */
function providerUser(string $provider, string $email, array $change = []): array
{
    $user = match ($provider) {
        'github' => ['login' => 'visitor', 'id' => 4711, 'node_id' => 'MDQ', 'avatar_url' => 'https://a.example/1', 'name' => 'Zoë / Visitor', 'email' => 'public@example.com'],
        'gitlab' => ['id' => 4711, 'username' => 'visitor', 'name' => 'Visitor', 'email' => $email, 'avatar_url' => null, 'confirmed_at' => '2026-01-01T00:00:00Z'],
        'bitbucket' => ['uuid' => '{4711}', 'username' => 'visitor', 'display_name' => 'Visitor'],
        'discord' => ['id' => '4711', 'username' => 'visitor', 'discriminator' => '0', 'email' => $email, 'verified' => true, 'avatar' => null],
        'azure' => ['id' => 'a-4711', 'displayName' => 'Visitor', 'userPrincipalName' => $email, 'mail' => null],
        'clerk' => ['user_id' => 'user_4711', 'name' => 'Visitor', 'email' => $email, 'email_verified' => true],
        default => ['sub' => '4711', 'name' => 'Visitor', 'email' => $email, 'email_verified' => true, 'picture' => 'https://a.example/1'],
    };

    return [...$user, ...$change];
}

/** The replies of a provider for one sign-in. */
function providerReplies(string $provider, string $email, array $change = []): array
{
    $address = ['github' => 'GET https://api.github.com/user', 'gitlab' => '/api/v4/user', 'bitbucket' => 'GET https://api.bitbucket.org/2.0/user', 'discord' => '/users/@me', 'azure' => 'GET https://graph.microsoft.com/v1.0/me'][$provider] ?? 'userinfo';

    return optionalReplies([
        ['match' => 'POST ', 'body' => ['access_token' => 'access/token', 'token_type' => 'bearer', 'expires_in' => 3600]],
        ['match' => 'GET https://api.github.com/user/emails', 'body' => [['email' => 'old@example.com', 'primary' => false, 'verified' => true], ['email' => $email, 'primary' => true, 'verified' => true]]],
        ['match' => 'GET https://api.bitbucket.org/2.0/user/emails', 'body' => ['values' => [['type' => 'email', 'email' => $email, 'is_primary' => true, 'is_confirmed' => true]]]],
        ['match' => $address, 'body' => providerUser($provider, $email, $change)],
    ]);
}

function signInWithProvider(LaravelGoWebBrowser $browser, string $provider, string $email, array $change = []): LaravelGoWebReply
{
    $query = openProvider($browser, $provider);

    return $browser->outside(http: providerReplies($provider, $email, $change))->get("/auth/$provider/callback?code=code-1&state={$query['state']}");
}

function signedInUser(LaravelGoWebBrowser $browser): ?int
{
    foreach ($browser->lab->rawSession((string) $browser->sessionId()) ?? [] as $key => $value) {
        if (str_starts_with($key, 'login_web_')) {
            return $value;
        }
    }

    return null;
}

/** @return array{0: OpenSSLAsymmetricKey, 1: array<string, string>} a signing key and its JWK */
function issuerKey(string $kid): array
{
    static $keys = [];
    if (! isset($keys[$kid])) {
        $key = openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
        $rsa = openssl_pkey_get_details($key)['rsa'];
        $keys[$kid] = [$key, ['kty' => 'RSA', 'use' => 'sig', 'alg' => 'RS256', 'kid' => $kid, 'n' => JWT::urlsafeB64Encode($rsa['n']), 'e' => JWT::urlsafeB64Encode($rsa['e'])]];
    }

    return $keys[$kid];
}

/** The time of the current test. Both runs get the same claims. */
function issuerTime(bool $next = false): int
{
    static $time = 0;

    return $time = $next ? time() : $time;
}

/** The replies of an OpenID Connect issuer. A null claim is left out, and a negative expiry counts from now. */
function issuerReplies(string $nonce, array $claims = [], array $userinfo = [], array $discovery = [], string $kid = 'one', array $keys = ['one']): array
{
    $claims = array_filter(['iss' => LARAVEL_GO_WEB_ISSUER, 'aud' => 'client~1 &', 'sub' => 'subject-1', 'exp' => issuerTime() + 300, 'iat' => issuerTime(), 'nonce' => $nonce, 'email' => 'visitor@example.com', 'email_verified' => true, ...$claims], fn (mixed $value): bool => $value !== null);

    if (($claims['exp'] ?? 0) < 0) {
        $claims['exp'] += issuerTime();
    }

    return optionalReplies([
        ['match' => 'openid-configuration', 'body' => [...['issuer' => LARAVEL_GO_WEB_ISSUER, 'authorization_endpoint' => LARAVEL_GO_WEB_ISSUER.'/authorize', 'token_endpoint' => LARAVEL_GO_WEB_ISSUER.'/token',
            'userinfo_endpoint' => LARAVEL_GO_WEB_ISSUER.'/me', 'jwks_uri' => LARAVEL_GO_WEB_ISSUER.'/keys'], ...$discovery]],
        ['match' => 'GET '.LARAVEL_GO_WEB_ISSUER.'/keys', 'body' => ['keys' => array_map(fn (string $kid): array => issuerKey($kid)[1], $keys)]],
        ['match' => 'POST '.LARAVEL_GO_WEB_ISSUER.'/token', 'body' => ['access_token' => 'access/token', 'id_token' => JWT::encode($claims, issuerKey($kid)[0], 'RS256', $kid)]],
        ['match' => 'GET '.LARAVEL_GO_WEB_ISSUER.'/me', 'body' => ['sub' => 'subject-1', 'given_name' => 'Vi', 'family_name' => 'Sitor', ...$userinfo]],
    ]);
}

function signInWithIssuer(LaravelGoWebBrowser $browser, mixed ...$replies): LaravelGoWebReply
{
    $query = openProvider($browser->outside(http: issuerReplies('')), 'oidc');

    return $browser->outside(http: issuerReplies($query['nonce'], ...$replies))->get("/auth/oidc/callback?code=code-1&state={$query['state']}");
}

$providers = ['github', 'gitlab', 'bitbucket', 'discord', 'azure', 'clerk', 'google', 'infomaniak', 'zitadel', 'authentik'];

describe('sign-in OAuth', function () use ($providers) {
    beforeEach(fn () => issuerTime(true));

    it('sends the browser to the provider', function (string $provider, array $values = [], array $instance = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($provider, $values, $instance) {
            instanceSettingsOf($instance);
            providerSetting($provider, $values);
            expect(openProvider($browser->outside(http: issuerReplies('')), $provider)['state'])->toHaveLength(40);
        });
    })->with([...array_combine($providers, array_map(fn (string $provider): array => [$provider], $providers)), 'oidc' => ['oidc'],
        'own gitlab' => ['gitlab', ['base_url' => 'https://git.example.com/']], 'google workspace' => ['google', ['tenant' => 'example.com']], 'google without workspace' => ['google', ['tenant' => '']],
        'zitadel without address' => ['zitadel', ['base_url' => null]], 'own redirect' => ['github', ['redirect_uri' => 'https://other.example.com/cb?a=b']],
        'public address' => ['github', [], ['fqdn' => null, 'public_ipv4' => '192.0.2.4']], 'public IPv6' => ['github', [], ['fqdn' => null, 'public_ipv4' => null, 'public_ipv6' => '2001:db8::1']],
        'domain' => ['github', [], ['fqdn' => 'https://coolify.example.com']], 'oidc scopes' => ['oidc', ['scopes' => 'openid,email  groups email', 'use_pkce' => false]]]);

    it('refuses a provider that is not ready', function (string $provider, array $values) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($provider, $values) {
            providerSetting('github', $values);
            foreach (['redirect', 'callback?code=1&state=2'] as $page) {
                $browser->get("/auth/$provider/$page".(str_contains($page, '?') ? '&' : '?').'ui=svelte');
            }
            $browser->visit('/login');
        });
    })->with(['disabled' => ['github', ['enabled' => false]], 'unknown' => ['nobody', []], 'without secret' => ['github', ['client_secret' => null]], 'blank client' => ['github', ['client_id' => ' ']]]);

    it('creates an account and signs it in', function (string $provider) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($provider) {
            providerSetting($provider, ['allow_registration' => true]);
            $browser->outside();
            $planted = guestSession($browser)->sessionId();
            expect(signInWithProvider($browser, $provider, 'Visitor@Example.com')->location())->toBe(LaravelGoWebLab::ORIGIN)
                ->and($browser->sessionId())->not->toBe($planted)->and($browser->lab->rawSession($planted))->toBeNull()
                ->and(DB::table('users')->where('id', signedInUser($browser))->value('email'))->toBe('visitor@example.com');
        });
    })->with($providers);

    it('links the identity to the account with the same address', function (string $provider) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($provider) {
            providerSetting($provider);
            signInWithProvider($browser, $provider, 'OWNER@coolify.test');
            expect(signedInUser($browser))->toBe($lab->ids['users']['owner']);
            $browser->forgetSession();
            signInWithProvider($browser, $provider, 'changed@example.com');
            expect(signedInUser($browser))->toBe($lab->ids['users']['owner']);
        });
    })->with($providers);

    it('needs a verified address', function (string $provider, array $change, string $email = 'owner@coolify.test', array $values = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($provider, $change, $email, $values) {
            providerSetting($provider, ['allow_registration' => true, ...$values]);
            signInWithProvider($browser, $provider, $email, $change);
            $browser->visit('/login');
            expect(signedInUser($browser))->toBeNull();
        });
    })->with(['gitlab' => ['gitlab', ['confirmed_at' => null]], 'discord' => ['discord', ['verified' => false]], 'text' => ['authentik', ['email_verified' => 'true']], 'missing' => ['google', ['email_verified' => null]],
        'new account' => ['zitadel', ['email_verified' => false], 'visitor@example.com'], 'setting does not help an existing account' => ['zitadel', ['email_verified' => false], 'owner@coolify.test', ['require_email_verified' => false]]]);

    it('accepts an unverified address for a new account when the provider may', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            providerSetting('authentik', ['allow_registration' => true, 'require_email_verified' => false]);
            signInWithProvider($browser, 'authentik', 'visitor@example.com', ['email_verified' => false]);
            expect(signedInUser($browser))->not->toBeNull();
        });
    });

    it('refuses a user that the provider does not describe', function (string $provider, array $change, string $email = 'owner@coolify.test', array $values = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($provider, $change, $email, $values) {
            providerSetting($provider, $values);
            signInWithProvider($browser, $provider, $email, $change);
            expect(signedInUser($browser))->toBeNull();
        });
    })->with(['no id' => ['gitlab', ['id' => null]], 'blank id' => ['google', ['sub' => ' ']], 'number with fraction' => ['github', ['id' => 1.5]], 'no address' => ['github', [], ''], 'bad address' => ['github', [], 'owner'],
        'other workspace' => ['google', ['hd' => 'other.example'], 'owner@coolify.test', ['tenant' => 'example.com']], 'no workspace' => ['google', [], 'owner@coolify.test', ['tenant' => '*']]]);

    it('accepts an account of the workspace', function (string $tenant) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($tenant) {
            providerSetting('google', ['tenant' => $tenant]);
            signInWithProvider($browser, 'google', 'owner@coolify.test', ['hd' => 'Example.com']);
            expect(signedInUser($browser))->not->toBeNull();
        });
    })->with(['example.com', ' EXAMPLE.com ', '*']);

    it('keeps an identity to one instance of the provider and one account', function (array $values, bool $allowed) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($values, $allowed) {
            DB::table('oauth_identities')->insert(['user_id' => $lab->ids['users']['owner'], 'provider' => 'gitlab', 'issuer' => 'https://git.example.com', 'provider_user_id' => '4711', 'created_at' => now(), 'updated_at' => now()]);
            providerSetting('gitlab', $values);
            signInWithProvider($browser, 'gitlab', 'owner@coolify.test');
            $browser->visit('/login');
            expect(signedInUser($browser))->toBe($allowed ? $lab->ids['users']['owner'] : null);
        });
    })->with(['same' => [['base_url' => 'HTTPS://GIT.example.com:443/'], true], 'gitlab.com' => [['base_url' => null], false], 'other port' => [['base_url' => 'https://git.example.com:8443'], false]]);

    it('creates no account while the registration is closed', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            instanceSettingsOf(['is_registration_enabled' => false]);
            providerSetting('github', ['allow_registration' => false]);
            signInWithProvider($browser, 'github', 'visitor@example.com');
            $browser->visit('/login');
            expect(DB::table('users')->where('email', 'visitor@example.com')->exists())->toBeFalse();
        });
    });

    it('creates an account while the instance allows it', function (array $values) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($values) {
            instanceSettingsOf(['is_registration_enabled' => true]);
            providerSetting('github', $values);
            signInWithProvider($browser, 'github', 'visitor@example.com', ['name' => null]);
            expect(signedInUser($browser))->not->toBeNull();
        });
    })->with(['open' => [['allow_registration' => false]], 'into the root team' => [['auto_join_root_team' => true]]]);

    it('makes the first account the root user', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            DB::table('users')->delete();
            instanceSettingsOf(['is_registration_enabled' => true]);
            providerSetting('github', ['auto_join_root_team' => true]);
            signInWithProvider($browser, 'github', 'visitor@example.com');
            expect(signedInUser($browser))->toBe(0);
        });
    });

    it('takes an account away from somebody who did not prove the address', function (array $values, bool $allowed, bool $foreign = false) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($values, $allowed, $foreign) {
            $id = $lab->ids['users']['new'];
            DB::table('users')->where('id', $id)->update(['name' => 'new', ...$values]);
            if (! $foreign) {
                DB::table('teams')->whereIn('id', DB::table('team_user')->where('user_id', $id)->select('team_id'))->update(['personal_team' => true]);
            }
            DB::table('personal_access_tokens')->insert(['tokenable_type' => 'App\Models\User', 'tokenable_id' => $id, 'name' => 'planted', 'token' => str_repeat('a', 64), 'team_id' => (string) DB::table('team_user')->where('user_id', $id)->value('team_id'), 'abilities' => '["root"]']);
            DB::table('sessions')->insert(['id' => str_repeat('s', 40), 'user_id' => $id, 'payload' => '', 'last_activity' => time()]);
            providerSetting('github');
            signInWithProvider($browser, 'github', 'new@coolify.test');
            $browser->visit('/login');
            expect(signedInUser($browser))->toBe($allowed ? $id : null);
        });
    })->with(['verified' => [[], true], 'not verified' => [['email_verified_at' => null], true], 'without password' => [['email_verified_at' => null, 'password' => null], true],
        'new invitation' => [['email_verified_at' => null, 'created_by_invitation' => true, 'force_password_reset' => true], true],
        'used invitation' => [['email_verified_at' => null, 'created_by_invitation' => true, 'force_password_reset' => false], false],
        'invited member of a team' => [['email_verified_at' => null, 'created_by_invitation' => true, 'force_password_reset' => true], false, true]]);

    it('lets an account from before the identities in without a verified address', function (array $values, bool $allowed) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($values, $allowed) {
            DB::table('users')->where('id', $lab->ids['users']['owner'])->update(['created_before_oauth_identities' => true, ...$values]);
            providerSetting('discord');
            signInWithProvider($browser, 'discord', 'owner@coolify.test', ['verified' => false]);
            expect(signedInUser($browser) !== null)->toBe($allowed);
        });
    })->with(['without password' => [['password' => null], true], 'with password' => [[], false]]);

    it('asks for the second factor', function (?string $current) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($current) {
            providerSetting('github');
            if ($current !== null) {
                $browser->login($current, ['remember' => 'on']);
            }
            expect(signInWithProvider($browser, 'github', 'guarded@coolify.test')->location())->toEndWith('/two-factor-challenge')->and(signedInUser($browser))->toBeNull();
            $browser->visit('/two-factor-challenge');
            $browser->switched()->post('/two-factor-challenge', ['recovery_code' => 'recovery-one-1']);
            expect(signedInUser($browser))->not->toBeNull();
        });
    })->with(['guest' => [null], 'other user' => ['owner']]);

    it('replaces the user of the browser', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) {
            providerSetting('github');
            $browser->login('member');
            signInWithProvider($browser, 'github', 'undecided@coolify.test');
            expect(signedInUser($browser))->toBe($lab->ids['users']['undecided']);
        });
    });

    it('uses a state once and only in the browser that has it', function (string $case) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($case) {
            providerSetting('github');
            $state = openProvider($browser, 'github')['state'];
            $browser->outside(http: providerReplies('github', 'owner@coolify.test'));
            if ($case === 'replay') {
                $browser->get("/auth/github/callback?code=1&state=$state");
                expect(signedInUser($browser))->not->toBeNull();
                $browser->get("/auth/github/callback?code=1&state=$state");
                $browser->visit('/login');

                return;
            }
            $browser->forgetSession();
            $browser->get("/auth/github/callback?code=1&state=$state");
            expect(signedInUser($browser))->toBeNull();
        });
    })->with(['replay', 'other browser']);

    // PHP has this rule after the next merge of main. Then this can use inBothRuntimes().
    it('refuses another state and keeps the newest one', function (string $query) {
        inGo(function (LaravelGoWebBrowser $browser) use ($query) {
            providerSetting('github');
            $state = openProvider($browser, 'github')['state'];
            $browser->outside(http: providerReplies('github', 'owner@coolify.test'));
            $browser->get('/auth/github/callback?code=1'.str_replace('STATE', $state, $query));
            expect(signedInUser($browser))->toBeNull();
            $browser->get("/auth/github/callback?code=1&state=$state");
            expect(signedInUser($browser))->not->toBeNull();
        });
    })->with(['wrong' => '&state='.str_repeat('a', 40), 'missing' => '', 'list' => '&state[]=STATE']);

    it('continues on the other runtime', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            providerSetting('oidc');
            $query = openProvider($browser->outside(http: issuerReplies('')), 'oidc');
            $browser->switched()->outside(http: issuerReplies($query['nonce'], ['email' => 'owner@coolify.test']))->get("/auth/oidc/callback?code=1&state={$query['state']}");
            expect(signedInUser($browser))->not->toBeNull();
        });
    });

    it('reports a failure of the provider', function (array $replies, string $query = 'code=1&') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($replies, $query) {
            providerSetting('github');
            $state = openProvider($browser, 'github')['state'];
            $browser->outside(http: $replies)->get("/auth/github/callback?{$query}state=$state");
            $browser->visit('/login');
            expect(signedInUser($browser))->toBeNull();
        });
    })->with(['token refused' => [[['match' => 'POST', 'status' => 400, 'body' => ['error' => 'bad']]]], 'token down' => [[['match' => 'POST', 'status' => 502]]],
        'user refused' => [[['match' => 'POST', 'body' => ['error' => 'bad_verification_code']], ['match' => 'GET', 'status' => 401]]], 'cancelled' => [[['match' => 'POST', 'status' => 400]], 'error=access_denied&'],
        'incomplete user' => [[['match' => 'POST', 'body' => ['access_token' => 'a']], ['match' => 'emails', 'body' => []], ['match' => 'GET', 'body' => ['id' => 1]]]],
        'addresses refused' => [[['match' => 'POST', 'body' => ['access_token' => 'a']], ['match' => 'emails', 'status' => 403], ['match' => 'GET', 'body' => providerUser('github', '')]]]]);
});

describe('sign-in OpenID Connect', function () {
    beforeEach(fn () => issuerTime(true));

    it('signs a user in', function (array $values, array $claims, array $userinfo = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($values, $claims, $userinfo) {
            providerSetting('oidc', ['allow_registration' => true, ...$values]);
            signInWithIssuer($browser, claims: $claims, userinfo: $userinfo);
            expect(signedInUser($browser))->not->toBeNull();
        });
    })->with(['new account' => [[], []], 'without PKCE' => [['use_pkce' => false], []], 'existing account' => [[], ['email' => 'owner@coolify.test']], 'address from userinfo' => [[], ['email' => null, 'email_verified' => null], ['email' => 'owner@coolify.test', 'email_verified' => true]],
        'verified by Entra' => [[], ['email_verified' => null, 'xms_edov' => true]], 'audience list' => [[], ['aud' => ['client~1 &', 'other'], 'azp' => 'client~1 &']], 'unverified new account' => [['require_email_verified' => false], ['email_verified' => false]],
        'clock skew' => [['clock_skew_seconds' => 120], ['exp' => -90]]]);

    it('refuses a token that is not for this sign-in', function (array $claims, array $userinfo = [], array $values = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($claims, $userinfo, $values) {
            providerSetting('oidc', ['allow_registration' => true, ...$values]);
            signInWithIssuer($browser, claims: $claims, userinfo: $userinfo);
            $browser->visit('/login');
            expect(signedInUser($browser))->toBeNull();
        });
    })->with(['nonce' => [['nonce' => 'other']], 'no nonce' => [['nonce' => null]], 'issuer' => [['iss' => 'https://other.example.com']], 'audience' => [['aud' => 'other']], 'expired' => [['exp' => 1000]], 'no expiry' => [['exp' => null]], 'not yet' => [['nbf' => 4102444800]],
        'no subject' => [['sub' => null]], 'other subject in userinfo' => [[], ['sub' => 'subject-2']], 'party' => [['azp' => 'other']], 'unverified' => [['email_verified' => false]],
        'unverified existing account' => [['email' => 'owner@coolify.test', 'email_verified' => false], [], ['require_email_verified' => false]]]);

    it('reads new keys of the issuer', function (string $kid, array $keys, bool $allowed) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($kid, $keys, $allowed) {
            providerSetting('oidc');
            signInWithIssuer($browser, claims: ['email' => 'owner@coolify.test']);
            $browser->forgetSession();
            signInWithIssuer($browser, claims: ['email' => 'owner@coolify.test'], kid: $kid, keys: $keys);
            expect(signedInUser($browser) !== null)->toBe($allowed);
        });
    })->with(['rotated' => ['two', ['one', 'two'], true], 'unknown' => ['three', ['one'], false]]);

    it('uses a sign-in for ten minutes', function (int $age, bool $allowed) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($age, $allowed) {
            providerSetting('oidc');
            $query = openProvider($browser->outside(http: issuerReplies('')), 'oidc');
            $session = $lab->rawSession($browser->sessionId());
            foreach (['nonce', 'code_verifier'] as $name) {
                $session['oidc'][$name][$query['state']]['expires_at'] -= $age;
            }
            $lab->writeSession($browser->sessionId(), $session);
            $browser->outside(http: issuerReplies($query['nonce'], ['email' => 'owner@coolify.test']))->get("/auth/oidc/callback?code=1&state={$query['state']}");
            expect(signedInUser($browser) !== null)->toBe($allowed);
        });
    })->with([[540, true], [660, false]]);

    it('refuses a wrong discovery document', function (array $discovery, array $values = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($discovery, $values) {
            providerSetting('oidc', $values);
            $browser->random(['state', 'nonce', 'code_verifier']);
            expect($browser->outside(http: issuerReplies('', discovery: $discovery))->get('/auth/oidc/redirect?ui=svelte')->status)->toBe(500);
        });
    })->with(['other issuer' => [['issuer' => 'https://other.example.com']], 'no keys' => [['jwks_uri' => null]], 'plain HTTP' => [[], ['base_url' => 'http://sso.example.com']]]);
});
