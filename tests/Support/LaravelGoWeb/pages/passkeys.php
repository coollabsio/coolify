<?php

use Illuminate\Support\Facades\DB;

// Browsers allow passkeys on localhost without HTTPS. The session cookie keeps its name there.
const LARAVEL_GO_WEB_LOCAL = ['Host' => 'localhost', 'Accept' => 'application/json'];
const LARAVEL_GO_WEB_PASSKEY_ORIGIN = 'http://localhost';

function base64Url(string $bytes): string
{
    return rtrim(strtr(base64_encode($bytes), '+/', '-_'), '=');
}

/** An authenticator with one ES256 key. Both runs use the same key and the same credential id. */
final class LaravelGoWebAuthenticator
{
    /** @var array<string, self> */
    private static array $all = [];

    private OpenSSLAsymmetricKey $key;

    public readonly string $id;

    private function __construct(string $name)
    {
        $this->key = openssl_pkey_new(['curve_name' => 'prime256v1', 'private_key_type' => OPENSSL_KEYTYPE_EC]);
        $this->id = hash('sha256', $name, true);
    }

    public static function named(string $name): self
    {
        return self::$all[$name] ??= new self($name);
    }

    private function client(string $type, array $options, array $change): string
    {
        return json_encode([...['type' => $type, 'challenge' => $options['challenge'], 'origin' => LARAVEL_GO_WEB_PASSKEY_ORIGIN, 'crossOrigin' => false], ...$change], JSON_UNESCAPED_SLASHES);
    }

    private function data(int $flags, int $counter, string $domain, string $attested = ''): string
    {
        return hash('sha256', $domain, true).chr($flags).pack('N', $counter).$attested;
    }

    /** The answer of navigator.credentials.create(). Flags: 1 present, 4 verified, 8 can have a backup, 16 has one, 64 new key. */
    public function create(array $options, array $client = [], int $flags = 0x45, int $counter = 0, string $format = 'none', int $algorithm = 0x26, string $domain = 'localhost', string $aaguid = "\0\0\0\0\0\0\0\0\0\0\0\0\0\0\0\0"): array
    {
        $ec = openssl_pkey_get_details($this->key)['ec'];
        $public = "\xA5\x01\x02\x03".chr($algorithm)."\x20\x01\x21\x58\x20".str_pad($ec['x'], 32, "\0", STR_PAD_LEFT)."\x22\x58\x20".str_pad($ec['y'], 32, "\0", STR_PAD_LEFT);
        $data = $this->data($flags, $counter, $domain, $aaguid.pack('n', strlen($this->id)).$this->id.$public);
        $object = "\xA3\x63fmt".chr(0x60 + strlen($format)).$format."\x67attStmt\xA0\x68authData\x59".pack('n', strlen($data)).$data;

        return $this->answer(['clientDataJSON' => base64Url($this->client('webauthn.create', $options, $client)), 'attestationObject' => base64Url($object), 'transports' => ['internal', 'hybrid']]);
    }

    /** The answer of navigator.credentials.get(). */
    public function get(array $options, array $client = [], int $flags = 0x05, int $counter = 0, ?string $handle = null, string $domain = 'localhost', bool $forged = false): array
    {
        $client = $this->client('webauthn.get', $options, $client);
        $data = $this->data($flags, $counter, $domain);
        openssl_sign($data.hash('sha256', $forged ? 'other' : $client, true), $signature, $this->key, OPENSSL_ALGO_SHA256);

        return $this->answer(['clientDataJSON' => base64Url($client), 'authenticatorData' => base64Url($data), 'signature' => base64Url($signature), 'userHandle' => $handle === null ? null : base64Url($handle)]);
    }

    private function answer(array $response): array
    {
        return ['id' => base64Url($this->id), 'rawId' => base64Url($this->id), 'type' => 'public-key', 'authenticatorAttachment' => 'platform', 'clientExtensionResults' => [], 'response' => $response];
    }
}

function passkeyPage(LaravelGoWebBrowser $browser): void
{
    $browser->random(['challenge']);
}

function passkeyOptions(LaravelGoWebBrowser $browser, string $path): array
{
    return json_decode($browser->get($path, LARAVEL_GO_WEB_LOCAL)->body, true)['options'] ?? ['challenge' => 'none'];
}

function confirmedLogin(LaravelGoWebBrowser $browser, string $user): void
{
    $browser->login($user);
    $browser->post('/user/confirm-password', ['password' => LARAVEL_GO_WEB_PASSWORD], ['Accept' => 'application/json']);
}

function removePasskey(LaravelGoWebBrowser $browser, string $path, array $form, array $headers): void
{
    $browser->send('DELETE', $path, $form, ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? ''), ...$headers]);
}

/** Adds a passkey to a user, and signs the user out. Returns the user handle. */
function addPasskey(LaravelGoWebBrowser $browser, string $user, string $device = 'laptop', mixed ...$answer): string
{
    confirmedLogin($browser, $user);
    $options = passkeyOptions($browser, '/user/passkeys/options');
    $reply = $browser->post('/user/passkeys', ['name' => 'My laptop', 'credential' => LaravelGoWebAuthenticator::named($device)->create($options, ...$answer)], LARAVEL_GO_WEB_LOCAL);
    expect($reply->status)->toBe(200);
    $browser->forgetSession();

    return base64_decode(strtr($options['user']['id'], '-_', '+/'));
}

describe('sign-in passkeys', function () {
    it('registers a passkey and signs in with it', function (array $answer, array $form = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($answer, $form) {
            passkeyPage($browser);
            $handle = addPasskey($browser, 'owner', 'laptop', ...$answer);
            guestSession($browser, ['Host' => 'localhost']);
            $planted = $browser->sessionId();
            $options = passkeyOptions($browser, '/passkeys/login/options');
            $flags = 0x05 | (($answer['flags'] ?? 0) & 0x18);
            $reply = $browser->post('/passkeys/login', ['credential' => LaravelGoWebAuthenticator::named('laptop')->get($options, handle: $handle, flags: $flags, counter: 7), ...$form], LARAVEL_GO_WEB_LOCAL);
            expect($reply->status)->toBe(200)->and(signedInUser($browser))->toBe($lab->ids['users']['owner'])
                ->and($browser->sessionId())->not->toBe($planted)->and($lab->rawSession($planted))->toBeNull();
        });
    })->with(['device key' => [[]], 'synced key' => [['flags' => 0x5D]], 'known product' => [['aaguid' => hex2bin('08987058cadc4b81b6e130de50dcbe96')]], 'remember' => [[], ['remember' => true]]]);

    it('works in both runtimes', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            passkeyPage($browser);
            $handle = addPasskey($browser, 'owner');
            guestSession($browser, ['Host' => 'localhost']);
            $options = passkeyOptions($browser, '/passkeys/login/options');
            expect($browser->switched()->post('/passkeys/login', ['credential' => LaravelGoWebAuthenticator::named('laptop')->get($options, handle: $handle, counter: 1)], LARAVEL_GO_WEB_LOCAL)->status)->toBe(200);
            $browser->forgetSession();
            guestSession($browser, ['Host' => 'localhost']);
            $options = passkeyOptions($browser, '/passkeys/login/options');
            expect($browser->switched()->post('/passkeys/login', ['credential' => LaravelGoWebAuthenticator::named('laptop')->get($options, handle: $handle, counter: 2)], LARAVEL_GO_WEB_LOCAL)->status)->toBe(200);
        });
    });

    it('refuses an answer that is not for this login', function (Closure $answer) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($answer) {
            passkeyPage($browser);
            $handle = addPasskey($browser, 'owner', counter: 5);
            guestSession($browser, ['Host' => 'localhost']);
            $options = passkeyOptions($browser, '/passkeys/login/options');
            $credential = $answer(LaravelGoWebAuthenticator::named('laptop'), $options, $handle);
            expect($browser->post('/passkeys/login', ['credential' => $credential], LARAVEL_GO_WEB_LOCAL)->status)->toBe(422)->and(signedInUser($browser))->toBeNull();
        });
    })->with([
        'challenge' => [fn ($device, $options, $handle) => $device->get(['challenge' => base64Url(str_repeat('x', 32))], handle: $handle, counter: 6)],
        'origin' => [fn ($device, $options, $handle) => $device->get($options, ['origin' => 'https://evil.example.com'], handle: $handle, counter: 6)],
        'port' => [fn ($device, $options, $handle) => $device->get($options, ['origin' => LARAVEL_GO_WEB_PASSKEY_ORIGIN.':8443'], handle: $handle, counter: 6)],
        'other scheme' => [fn ($device, $options, $handle) => $device->get($options, ['origin' => 'https://localhost'], handle: $handle, counter: 6)],
        'framed page' => [fn ($device, $options, $handle) => $device->get($options, ['crossOrigin' => true, 'topOrigin' => 'https://evil.example.com'], handle: $handle, counter: 6)],
        'type' => [fn ($device, $options, $handle) => $device->get($options, ['type' => 'webauthn.create'], handle: $handle, counter: 6)],
        'domain' => [fn ($device, $options, $handle) => $device->get($options, handle: $handle, counter: 6, domain: 'evil.example.com')],
        'signature' => [fn ($device, $options, $handle) => $device->get($options, handle: $handle, counter: 6, forged: true)],
        'user is not verified' => [fn ($device, $options, $handle) => $device->get($options, handle: $handle, counter: 6, flags: 0x01)],
        'nobody is present' => [fn ($device, $options, $handle) => $device->get($options, handle: $handle, counter: 6, flags: 0x04)],
        'backup without permission' => [fn ($device, $options, $handle) => $device->get($options, handle: $handle, counter: 6, flags: 0x15)],
        'changed backup permission' => [fn ($device, $options, $handle) => $device->get($options, handle: $handle, counter: 6, flags: 0x0D)],
        'old counter' => [fn ($device, $options, $handle) => $device->get($options, handle: $handle, counter: 5)],
        'no counter' => [fn ($device, $options, $handle) => $device->get($options, handle: $handle, counter: 0)],
        'user handle' => [fn ($device, $options, $handle) => $device->get($options, handle: 'somebody', counter: 6)],
        'unknown key' => [fn ($device, $options, $handle) => LaravelGoWebAuthenticator::named('unknown')->get($options, handle: $handle, counter: 6)],
        'other id' => [fn ($device, $options, $handle) => ['id' => 'AAAA', ...array_diff_key($device->get($options, handle: $handle, counter: 6), ['id' => 1])]],
        'new key' => [fn ($device, $options, $handle) => $device->create($options)],
        'text' => [fn () => 'text'], 'nothing' => [fn () => null], 'empty response' => [fn ($device, $options) => [...$device->get($options), 'response' => []]],
        'wrong type' => [fn ($device, $options) => [...$device->get($options), 'type' => 'password']], 'lists' => [fn ($device, $options) => [...$device->get($options), 'id' => ['a'], 'rawId' => ['b']]],
    ]);

    it('accepts an answer once', function (string $case) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($case) {
            passkeyPage($browser);
            $handle = addPasskey($browser, 'owner');
            guestSession($browser, ['Host' => 'localhost']);
            $device = LaravelGoWebAuthenticator::named('laptop');
            // The authenticator has no counter, so only the challenge stops the second use.
            $credential = $device->get(passkeyOptions($browser, '/passkeys/login/options'), handle: $handle);
            if ($case === 'failed first') {
                $browser->post('/passkeys/login', ['credential' => $device->get(['challenge' => 'AAAA'], handle: $handle)], LARAVEL_GO_WEB_LOCAL);
            } elseif ($case === 'other browser') {
                $browser->forgetSession();
                guestSession($browser, ['Host' => 'localhost']);
                passkeyOptions($browser, '/passkeys/login/options');
            } elseif ($case === 'new options') {
                passkeyOptions($browser, '/passkeys/login/options');
            } else {
                expect($browser->post('/passkeys/login', ['credential' => $credential], LARAVEL_GO_WEB_LOCAL)->status)->toBe(200);
                $browser->post('/logout');
            }
            expect($browser->post('/passkeys/login', ['credential' => $credential], LARAVEL_GO_WEB_LOCAL)->status)->toBe(422)->and(signedInUser($browser))->toBeNull();
        });
    })->with(['used', 'failed first', 'other browser', 'new options']);

    it('confirms the password page of the same user only', function (string $user, int $status) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $status) {
            passkeyPage($browser);
            $handle = addPasskey($browser, 'owner');
            addPasskey($browser, 'member', 'phone');
            $browser->login($user);
            $options = passkeyOptions($browser, '/passkeys/confirm/options');
            expect($browser->post('/passkeys/confirm', ['credential' => LaravelGoWebAuthenticator::named('laptop')->get($options, handle: $handle)], LARAVEL_GO_WEB_LOCAL)->status)->toBe($status);
            $browser->get('/user/confirmed-password-status', ['Accept' => 'application/json']);
        });
    })->with(['owner' => ['owner', 200], 'other user' => ['member', 422], 'user without passkey' => ['granted', 422]]);

    it('refuses a new passkey that it did not ask for', function (array $answer, bool $phpFails = false) {
        $scenario = function (LaravelGoWebBrowser $browser) use ($answer) {
            passkeyPage($browser);
            confirmedLogin($browser, 'owner');
            $options = [...passkeyOptions($browser, '/user/passkeys/options'), ...$answer['options'] ?? []];
            $reply = $browser->post('/user/passkeys', ['name' => 'Laptop', 'credential' => LaravelGoWebAuthenticator::named('laptop')->create($options, ...array_diff_key($answer, ['options' => 1]))], LARAVEL_GO_WEB_LOCAL);
            expect(DB::table('passkeys')->count())->toBe(0);

            return $reply;
        };
        // PHP answers a failed check with a server error.
        expect(($phpFails ? inGo($scenario) : inBothRuntimes($scenario))->status)->toBe(422);
    })->with(['challenge' => [['options' => ['challenge' => 'AAAA']], true], 'origin' => [['client' => ['origin' => 'https://evil.example.com']], true], 'domain' => [['domain' => 'evil.example.com'], true],
        'type' => [['client' => ['type' => 'webauthn.get']], true], 'user is not verified' => [['flags' => 0x41], true], 'algorithm' => [['algorithm' => 0x27], true], 'attestation' => [['format' => 'packed']]]);

    it('keeps one owner for a passkey and lists it for the next one', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            passkeyPage($browser);
            addPasskey($browser, 'owner');
            confirmedLogin($browser, 'member');
            foreach ([['laptop', 'Again'], ['phone', ''], ['phone', str_repeat('n', 256)], ['phone', 'Zoë / phone']] as [$device, $name]) {
                $options = passkeyOptions($browser, '/user/passkeys/options');
                $browser->post('/user/passkeys', ['name' => $name, 'credential' => LaravelGoWebAuthenticator::named($device)->create($options)], LARAVEL_GO_WEB_LOCAL);
            }
            passkeyOptions($browser, '/user/passkeys/options');
            passkeyOptions($browser, '/passkeys/confirm/options');
            $browser->post('/user/passkeys', ['name' => 'Laptop'], LARAVEL_GO_WEB_LOCAL);
            expect(DB::table('passkeys')->count())->toBe(2);
        });
    });

    it('needs the password for a new passkey and a login for each change', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            passkeyPage($browser);
            addPasskey($browser, 'owner');
            $id = DB::table('passkeys')->value('id');
            $browser->get('/user/passkeys/options', LARAVEL_GO_WEB_LOCAL);
            removePasskey($browser, "/user/passkeys/$id", [], LARAVEL_GO_WEB_LOCAL);
            $browser->login('member');
            $browser->get('/user/passkeys/options', LARAVEL_GO_WEB_LOCAL);
            $browser->get('/profile/passkeys/confirm?ui=svelte');
            removePasskey($browser, "/user/passkeys/$id", [], LARAVEL_GO_WEB_LOCAL);
            $browser->post('/user/confirm-password', ['password' => LARAVEL_GO_WEB_PASSWORD], ['Accept' => 'application/json']);
            $browser->get('/profile/passkeys/confirm?ui=svelte');
            $browser->get('/profile/passkeys/confirm?ui=other');
            foreach ([$id, 999] as $passkey) {
                removePasskey($browser, "/user/passkeys/$passkey", [], LARAVEL_GO_WEB_LOCAL);
            }
            expect(DB::table('passkeys')->count())->toBe(1);
        });
    });

    it('deletes the passkeys of the user', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            passkeyPage($browser);
            addPasskey($browser, 'owner');
            addPasskey($browser, 'owner', 'phone');
            $ids = DB::table('passkeys')->orderBy('id')->pluck('id');
            $browser->login('member');
            removePasskey($browser, "/profile/passkeys/$ids[0]", ['password' => LARAVEL_GO_WEB_PASSWORD], LARAVEL_GO_WEB_LOCAL);
            $browser->forgetSession();
            $browser->login('owner');
            removePasskey($browser, "/profile/passkeys/$ids[0]", ['password' => 'wrong'], LARAVEL_GO_WEB_LOCAL);
            removePasskey($browser, "/profile/passkeys/$ids[0]", ['password' => LARAVEL_GO_WEB_PASSWORD], LARAVEL_GO_WEB_LOCAL);
            $browser->post('/user/confirm-password', ['password' => LARAVEL_GO_WEB_PASSWORD], ['Accept' => 'application/json']);
            removePasskey($browser, "/user/passkeys/$ids[1]", [], LARAVEL_GO_WEB_LOCAL);
            expect(DB::table('passkeys')->count())->toBe(0);
        });
    });

    it('is not there without a secure address or while an admin turned it off', function (array $settings, array $headers) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($settings, $headers) {
            instanceSettingsOf($settings);
            $browser->get('/passkeys/login/options', $headers);
            confirmedLogin($browser, 'owner');
            $browser->get('/user/passkeys/options', $headers);
            removePasskey($browser, '/profile/passkeys/1', [], $headers);
        });
    })->with(['plain HTTP' => [['fqdn' => LaravelGoWebLab::ORIGIN], ['Accept' => 'application/json']], 'other domain' => [['fqdn' => 'https://other.example.com'], ['X-Forwarded-Proto' => 'https', 'Accept' => 'application/json']],
        'off' => [['is_passkey_enabled' => false], LARAVEL_GO_WEB_LOCAL]]);

    it('limits the requests of a client', function () {
        $statuses = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            passkeyPage($browser);
            guestSession($browser, ['Host' => 'localhost']);
            for ($i = 0; $i < 31; $i++) {
                $status = $browser->switched()->get('/passkeys/login/options', LARAVEL_GO_WEB_LOCAL)->status;
            }

            return $status;
        });
        expect($statuses)->toBe(429);
    });
});
