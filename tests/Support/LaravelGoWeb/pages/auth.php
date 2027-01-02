<?php

use App\Models\InstanceSettings;
use App\Models\TeamInvitation;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Symfony\Component\Process\Process;

const LARAVEL_GO_WEB_NEW_PASSWORD = 'N3w! password';
const LARAVEL_GO_WEB_SAFE_PASSWORD = [['match' => 'api.pwnedpasswords.com', 'body' => "0018A45C4D1DEF81644B54AB7F969B88D65:3\r\n"]];

function instanceSettingsOf(array $values): void
{
    if ($values !== []) {
        DB::table('instance_settings')->where('id', 0)->update($values);
    }
}

/** Starts a session in the runtime of the browser. */
function guestSession(LaravelGoWebBrowser $browser, array $headers = []): LaravelGoWebBrowser
{
    $browser->get('/verify?ui=svelte', $headers);

    return $browser;
}

/** An SMTP server that both runtimes send to. Returns the messages of the current run. */
function instanceMail(LaravelGoWebLab $lab): Closure
{
    static $server = null, $file = null;
    if ($server === null) {
        $directory = getenv('LARAVEL_GO_WEB_DIR');
        $file = "$directory/smtp.jsonl";
        $server = new Process([PHP_BINARY, __DIR__.'/../../LaravelGoStubs/smtp-server.php', "$directory/smtp-port", $file, 'pass'], timeout: null);
        $server->start();
        for ($i = 0; $i < 250 && ! is_file("$directory/smtp-port"); $i++) {
            usleep(20_000);
        }
        register_shutdown_function(fn () => $server->stop(1));
    }
    @unlink($file);
    InstanceSettings::find(0)->update(['resend_enabled' => false, 'smtp_enabled' => true, 'smtp_host' => '127.0.0.1', 'smtp_port' => (int) file_get_contents(getenv('LARAVEL_GO_WEB_DIR').'/smtp-port'),
        'smtp_encryption' => 'none', 'smtp_username' => 'me', 'smtp_password' => 'pass', 'smtp_from_address' => 'coolify@example.com', 'smtp_from_name' => 'Coolify', 'fqdn' => 'https://coolify.example.com']);

    return function (int $count) use ($file): array {
        for ($i = 0; $i < 250 && count(is_file($file) ? file($file) : []) < $count; $i++) {
            usleep(20_000);
        }

        return is_file($file) ? array_map(fn (string $line): array => json_decode(str_replace('\\"Coolify\\" <', 'Coolify <', $line), true), file($file)) : [];
    };
}

/** Runs the queued closures of PHP. Go sends its email in the background. */
function sendQueuedMail(LaravelGoWebBrowser $browser): void
{
    if ($browser->runtime === 'php') {
        Artisan::call('queue:work', ['--stop-when-empty' => true, '--queue' => 'high,default,low', '--tries' => 1, '--sleep' => 0, '--timeout' => 0]);
    }
}

/** Stores the token "known-reset-token". */
function resetToken(string $email, int $age = 0): void
{
    static $hash = null;
    $hash ??= password_hash('known-reset-token', PASSWORD_BCRYPT, ['cost' => 4]);
    DB::table('password_reset_tokens')->insert(['email' => $email, 'token' => $hash, 'created_at' => now()->subSeconds($age)]);
}

/** @return array{0: TeamInvitation, 1: string} the invitation and the token of its link */
function invitationFor(LaravelGoWebLab $lab, string $email, array $values = [], ?string $password = null): array
{
    $uuid = $values['uuid'] ?? 'invitation-one';
    // Both runs use the same token.
    static $tokens = [];
    $token = $tokens["$email $uuid $password"] ??= $password === null ? Str::random(32) : Crypt::encryptString("$email@@@$uuid@@@$password");
    $invitation = TeamInvitation::forceCreate(['uuid' => $uuid, 'team_id' => $lab->ids['teams']['garage'], 'email' => $email, 'role' => 'member', 'via' => 'link',
        'link' => LaravelGoWebLab::ORIGIN.($password === null ? "/invitations/$uuid?token=$token" : '/auth/link?token='.urlencode($token)), ...$values]);

    return [$invitation, $token];
}

describe('sign-in pages', function () {
    it('have the same props', function (string $path, array $settings = [], array $providers = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $settings, $providers) {
            instanceSettingsOf($settings);
            foreach ($providers as $name => $values) {
                DB::table('oauth_settings')->updateOrInsert(['provider' => $name], ['enabled' => true, 'client_id' => 'id', 'client_secret' => encrypt('secret'), ...$values]);
            }
            match ($path) {
                '/two-factor-challenge' => $browser->submitLogin('guarded'),
                '/user/confirm-password' => $browser->login(),
                '/verify' => DB::table('users')->where('name', 'member')->update(['email_verified_at' => null]) && $browser->login('member'),
                default => null,
            };
            expect($browser->get("$path?ui=svelte")->status)->toBe($path === '/register' && $providers !== [] ? 302 : 200);
            $browser->visit($path);
            $browser->get("$path?ui=svelte&email=%20a@b.c", ['Host' => 'localhost:8000']);
        });
    })->with(['/login', '/register', '/forgot-password', '/reset-password/abc%20d', '/two-factor-challenge', '/user/confirm-password', '/verify'])->with([
        'plain' => [], 'open registration' => [['is_registration_enabled' => true, 'smtp_enabled' => true, 'instance_name' => 'Lab']],
        'providers' => [['is_registration_enabled' => true, 'disable_registration_when_oauth_enabled' => true], ['github' => [], 'oidc' => ['base_url' => 'https://id.example.com'], 'azure' => ['custom_label' => 'Work <b>']]],
        'provider registration' => [['is_registration_enabled' => false], ['gitlab' => ['allow_registration' => true]]],
        'no passkeys' => [['is_passkey_enabled' => false]],
    ]);

    it('are closed for signed-in users, except the confirmation', function (string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path) {
            $browser->login();
            $browser->get("$path?ui=svelte");
            $browser->visit($path);
        });
    })->with(['/login', '/register', '/forgot-password', '/reset-password/abc', '/two-factor-challenge', '/user/confirm-password', '/verify']);

    it('ask for the code of a pending login', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->submitLogin('guarded');
            $browser->visit('/two-factor-challenge');
            $browser->post('/two-factor-challenge', ['code' => '000000']);
            $browser->visit('/two-factor-challenge');
        });
    });

    it('offer passkeys on the https domain of the instance', function (string $user, array $headers, ?string $fqdn, bool $available) {
        $page = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $headers, $fqdn) {
            instanceSettingsOf(['fqdn' => $fqdn]);
            DB::table('passkeys')->insert(['user_id' => $lab->ids['users']['owner'], 'name' => 'Key', 'credential_id' => 'abc', 'credential' => '{}']);
            $page = $browser->visit('/login', $headers)->page();
            $browser->login($user);
            $browser->visit('/user/confirm-password', $headers);

            return $page;
        });
        expect($page->props->passkeysAvailable)->toBe($available);
    })->with(['owner', 'member'])->with([
        'https' => [['X-Forwarded-Proto' => 'https'], 'https://coolify.test', true], 'other domain' => [['X-Forwarded-Proto' => 'https'], 'https://other.test', false],
        'http' => [[], 'http://coolify.test', false], 'localhost' => [['Host' => 'localhost:8000'], null, true], 'address' => [['Host' => '10.0.0.1', 'X-Forwarded-Proto' => 'https'], 'https://10.0.0.1', false],
    ]);
});

describe('sign-in registration', function () {
    $valid = ['name' => 'Zoë <b>Baker</b>', 'email' => 'zoe@example.com', 'password' => LARAVEL_GO_WEB_NEW_PASSWORD, 'password_confirmation' => LARAVEL_GO_WEB_NEW_PASSWORD];

    it('creates an account with a personal team and signs it in', function (array $form, array $headers = []) use ($valid) {
        $reply = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($valid, $form, $headers) {
            instanceSettingsOf(['is_registration_enabled' => true]);
            guestSession($browser)->outside(http: LARAVEL_GO_WEB_SAFE_PASSWORD);
            $planted = $browser->sessionId();
            $reply = $browser->post('/register?ui=svelte', [...$valid, ...$form], $headers);
            expect($browser->sessionId())->not->toBe($planted)->and($browser->lab->rawSession($planted))->toBeNull();
            $browser->visit('/verify');

            return $reply;
        });
        expect($reply->status)->toBe(302);
    })->with(['plain' => [[]], 'remember' => [['remember' => 'on']], 'upper case' => [['email' => ' ZOE@Example.com ']], 'json' => [[], ['Content-Type' => 'application/json', 'Accept' => 'application/json']]]);

    it('refuses bad input in the same way', function (array $form, array $http = LARAVEL_GO_WEB_SAFE_PASSWORD) use ($valid) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($valid, $form, $http) {
            instanceSettingsOf(['is_registration_enabled' => true]);
            guestSession($browser)->outside(http: $http);
            $browser->post('/register?ui=svelte', [...$valid, ...$form], ['Referer' => LaravelGoWebLab::ORIGIN.'/register?ui=svelte']);
            $browser->visit('/register');
            $browser->post('/register', [...$valid, ...$form], ['Accept' => 'application/json']);
        });
    })->with([
        'nothing' => [['name' => '', 'email' => '', 'password' => '', 'password_confirmation' => '']], 'lists' => [['name' => ['a'], 'password' => ['c']]],
        'long' => [['name' => str_repeat('n', 256), 'email' => str_repeat('e', 250).'@example.com']], 'bad email' => [['email' => 'not an email']], 'taken' => [['email' => 'owner@coolify.test']],
        'short' => [['password' => 'aB1!', 'password_confirmation' => 'aB1!']], 'weak' => [['password' => 'lowercase', 'password_confirmation' => 'lowercase']], 'digits' => [['password' => '123456789', 'password_confirmation' => '123456789']],
        'not confirmed' => [['password_confirmation' => 'other']], 'no confirmation' => [['password_confirmation' => null]], 'spaces' => [['password' => '         ', 'password_confirmation' => '         ']],
        'leaked' => [[], [['match' => 'api.pwnedpasswords.com', 'body' => substr(strtoupper(sha1(LARAVEL_GO_WEB_NEW_PASSWORD)), 5).':12']]],
        'padding' => [['name' => ''], [['match' => 'api.pwnedpasswords.com', 'body' => substr(strtoupper(sha1(LARAVEL_GO_WEB_NEW_PASSWORD)), 5).':0']]],
        'leak check is down' => [['name' => ''], [['match' => 'api.pwnedpasswords.com', 'status' => 500]]],
    ]);

    it('stays closed when an admin closed it', function (array $settings, array $providers = []) use ($valid) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($valid, $settings, $providers) {
            instanceSettingsOf($settings);
            foreach ($providers as $name) {
                DB::table('oauth_settings')->updateOrInsert(['provider' => $name], ['enabled' => true]);
            }
            expect(guestSession($browser)->post('/register?ui=svelte', $valid)->status)->toBe(403)
                ->and($browser->post('/register', $valid, ['Accept' => 'application/json'])->status)->toBe(403)->and(DB::table('users')->where('email', 'zoe@example.com')->exists())->toBeFalse();
        });
    })->with(['closed' => [['is_registration_enabled' => false]], 'only providers' => [['is_registration_enabled' => true, 'disable_registration_when_oauth_enabled' => true], ['github']]]);

    it('limits a client and an address in both runtimes together', function (string $email) use ($valid) {
        $statuses = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($valid, $email) {
            instanceSettingsOf(['is_registration_enabled' => true]);
            guestSession($browser);
            foreach ([1, 2, 3, 4] as $i) {
                $statuses[] = $browser->switched()->post('/register?ui=svelte', [...$valid, 'name' => '', 'password' => 'x', 'email' => str_replace('#', $i, $email)], ['Accept' => 'application/json'])->status;
            }

            return $statuses;
        });
        expect($statuses)->toBe([422, 422, 422, 429]);
    })->with(['client' => 'person#@example.com', 'address' => 'per.son+#@gmail.com']);

    it('makes the first account the root user while the setup window is open', function (?int $closes, int $status) use ($valid) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($valid, $closes, $status) {
            DB::table('users')->delete();
            instanceSettingsOf(['is_registration_enabled' => true]);
            if ($closes !== null) {
                $lab->redis()->set('pilot_database_pilot_cache_root-setup-window-closes-at', time() + $closes);
            }
            guestSession($browser)->outside(http: LARAVEL_GO_WEB_SAFE_PASSWORD);
            $browser->visit('/login');
            $browser->visit('/register');
            $browser->post('/register?ui=svelte', $valid);
            $browser->visit('/register');
            expect(DB::table('users')->where('id', 0)->count())->toBe($status);
        });
    })->with(['open' => [600, 1], 'closed' => [-1, 0], 'pending' => [null, 0]]);

    it('refuses the address of an account in another case', function () use ($valid) {
        // PHP passes the unique rule, and the database refuses the row.
        $reply = inGo(function (LaravelGoWebBrowser $browser) use ($valid) {
            instanceSettingsOf(['is_registration_enabled' => true]);

            return guestSession($browser)->outside(http: LARAVEL_GO_WEB_SAFE_PASSWORD)->post('/register', [...$valid, 'email' => 'OWNER@coolify.test'], ['Accept' => 'application/json']);
        });
        expect($reply->status)->toBe(422)->and(json_decode($reply->body, true)['errors'])->toBe(['email' => ['The email has already been taken.']]);
    });
});

describe('sign-in password reset', function () {
    it('sends one link, and answers the same for every address', function (string $email, int $count) {
        $mails = [];
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($email, $count, &$mails) {
            $browser->random(['token']);
            $sent = instanceMail($lab);
            guestSession($browser);
            $browser->post('/forgot-password?ui=svelte', ['email' => $email]);
            sendQueuedMail($browser);
            $sent($count);
            $browser->post('/forgot-password', ['email' => $email], ['Accept' => 'application/json']);
            sendQueuedMail($browser);
            usleep(200_000);
            $mails[$browser->runtime] = preg_replace('/[0-9a-f]{64}/', '<token>', json_encode($sent($count)), -1, $tokens);
            expect($tokens > 0)->toBe($count > 0)->and(count($sent($count)))->toBe($count);
            $browser->visit('/forgot-password');
        });
        expect(json_decode($mails['go'], true))->toEqual(json_decode($mails['php'], true));
    })->with(['account' => ['OWNER@coolify.test', 1], 'SSO account' => ['sso@coolify.test', 1], 'unknown' => ['nobody@coolify.test', 0]]);

    it('needs an email provider and an address', function (bool $mail, mixed $email) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($mail, $email) {
            if ($mail) {
                instanceMail($lab);
            }
            guestSession($browser)->post('/forgot-password?ui=svelte', ['email' => $email]);
            $browser->post('/forgot-password', ['email' => $email], ['Accept' => 'application/json']);
        });
    })->with(['off' => [false, 'owner@coolify.test'], 'no address' => [true, ''], 'no email' => [true, 'owner']]);

    it('limits the requests of a client', function () {
        $statuses = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) {
            guestSession($browser);
            foreach ([1, 2, 3, 4] as $i) {
                $statuses[] = $browser->switched()->post('/forgot-password', ['email' => "a$i@example.com"], ['Accept' => 'application/json'])->status;
            }

            return $statuses;
        });
        expect($statuses)->toBe([400, 400, 400, 429]);
    });

    it('sets the password once and ends every session', function (string $user, array $headers = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $headers) {
            $other = new LaravelGoWebBrowser($lab, 'php');
            $other->login($user);
            DB::table('users')->where('name', 'member')->update(['created_by_invitation' => true, 'two_factor_secret' => encrypt('x')]);
            $id = $lab->ids['users'][$user];
            DB::table('passkeys')->insert(['user_id' => $id, 'name' => 'Key', 'credential_id' => 'abc', 'credential' => '{}']);
            DB::table('teams')->where('name', 'Garage')->update(['personal_team' => true]);
            DB::table('team_user')->updateOrInsert(['user_id' => $id, 'team_id' => $lab->ids['teams']['garage']], ['role' => 'owner']);
            DB::table('users')->where('name', 'undecided')->update(['current_team_id' => $lab->ids['teams']['garage']]);
            TeamInvitation::forceCreate(['uuid' => 'garage-one', 'team_id' => $lab->ids['teams']['garage'], 'email' => 'x@example.com', 'role' => 'member', 'via' => 'link', 'link' => 'x']);
            foreach (['member' => 'bakery', 'undecided' => 'garage', 'owner' => 'garage'] as $name => $team) {
                DB::table('personal_access_tokens')->insert(['tokenable_type' => 'App\Models\User', 'tokenable_id' => $lab->ids['users'][$name], 'name' => "token of $name", 'token' => $name, 'team_id' => (string) $lab->ids['teams'][$team], 'abilities' => '["read"]']);
            }
            resetToken("$user@coolify.test");
            $form = ['token' => 'known-reset-token', 'email' => "$user@coolify.test", 'password' => LARAVEL_GO_WEB_NEW_PASSWORD, 'password_confirmation' => LARAVEL_GO_WEB_NEW_PASSWORD];
            guestSession($browser)->outside(http: LARAVEL_GO_WEB_SAFE_PASSWORD);
            // A weak password keeps the link.
            $browser->post('/reset-password?ui=svelte', [...$form, 'password' => 'weak'], $headers);
            $browser->post('/reset-password?ui=svelte', $form, $headers);
            $browser->visit('/login');
            expect(password_verify(LARAVEL_GO_WEB_NEW_PASSWORD, DB::table('users')->where('id', $id)->value('password')))->toBeTrue()
                ->and($other->get('/verify?ui=svelte')->location())->toContain('/login');
            // The link works only once.
            $browser->post('/reset-password?ui=svelte', [...$form, 'password' => 'An0ther! one', 'password_confirmation' => 'An0ther! one'], $headers);
            expect(password_verify(LARAVEL_GO_WEB_NEW_PASSWORD, DB::table('users')->where('id', $id)->value('password')))->toBeTrue();
            $browser->visit('/reset-password/x');
        });
    })->with(['owner' => ['owner'], 'invited account' => ['member'], 'forced' => ['forced'], 'json' => ['owner', ['Accept' => 'application/json']]]);

    it('refuses other links with one answer', function (array $form, int $age = 0) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $age) {
            resetToken('owner@coolify.test', $age);
            $form += ['token' => 'known-reset-token', 'email' => 'owner@coolify.test', 'password' => LARAVEL_GO_WEB_NEW_PASSWORD, 'password_confirmation' => LARAVEL_GO_WEB_NEW_PASSWORD];
            guestSession($browser)->post('/reset-password?ui=svelte', $form);
            $browser->post('/reset-password', $form, ['Accept' => 'application/json']);
        });
    })->with([
        'wrong token' => [['token' => 'other']], 'expired' => [[], 601], 'unknown account' => [['email' => 'nobody@coolify.test']], 'account of another link' => [['email' => 'member@coolify.test']],
        'other case' => [['email' => 'OWNER@coolify.test']], 'nothing' => [['token' => '', 'email' => '', 'password' => '']], 'no email' => [['email' => 'owner']],
    ]);

    it('takes as long for an unknown account as for a wrong token', function () {
        $times = inGo(function (LaravelGoWebBrowser $browser) {
            resetToken('owner@coolify.test');
            guestSession($browser);
            // The fastest try of each address, because other programs can slow down one of them.
            foreach (range(1, 4) as $try) {
                foreach (['owner@coolify.test', 'nobody@coolify.test', 'member@coolify.test'] as $email) {
                    $start = microtime(true);
                    $browser->post('/reset-password', ['token' => 'wrong', 'email' => $email, 'password' => 'x']);
                    $times[$email] = min($times[$email] ?? INF, microtime(true) - $start);
                }
            }

            return $times;
        });
        expect(min($times))->toBeGreaterThan(0.19)->and(max($times) - min($times))->toBeLessThan(0.1);
    });
});

describe('sign-in password change', function () {
    it('refuses a session from before a password change', function (string $page, array $headers = [], bool $changed = true) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($page, $headers, $changed) {
            $browser->login();
            $browser->visit('/projects');
            // A slow request can write the session back after the change deleted it.
            if ($changed) {
                DB::table('users')->where('email', 'owner@coolify.test')->update(['password' => password_hash(LARAVEL_GO_WEB_NEW_PASSWORD, PASSWORD_BCRYPT, ['cost' => 4])]);
            }
            $reply = $browser->get($page, $headers);
            expect($reply->status)->toBe($changed ? ($headers === [] ? 302 : 401) : 200);
            $browser->get($page, $headers);
        });
    })->with(['page' => ['/projects?ui=svelte'], 'json' => ['/projects?ui=svelte', ['Accept' => 'application/json']], 'same password' => ['/projects?ui=svelte', [], false]]);

    it('needs the current password and ends every session', function (array $form, array $headers = [], array $http = LARAVEL_GO_WEB_SAFE_PASSWORD) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($form, $headers, $http) {
            resetToken('owner@coolify.test');
            $other = new LaravelGoWebBrowser($lab, 'php');
            $other->login();
            $browser->login();
            $browser->visit('/projects');
            $browser->outside(http: $http)->send('PUT', '/user/password', ['current_password' => LARAVEL_GO_WEB_PASSWORD, 'password' => LARAVEL_GO_WEB_NEW_PASSWORD, 'password_confirmation' => LARAVEL_GO_WEB_NEW_PASSWORD, ...$form],
                ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']), 'Referer' => LaravelGoWebLab::ORIGIN.'/projects?ui=svelte', ...$headers]);
            expect($other->get('/verify?ui=svelte')->status)->toBe($form === [] ? 302 : 200);
            $browser->visit('/projects');
        });
    })->with(['changed' => [[]], 'json' => [[], ['Accept' => 'application/json']], 'wrong' => [['current_password' => 'x']], 'wrong json' => [['current_password' => 'x', 'password' => 'y'], ['Accept' => 'application/json']],
        'nothing' => [['current_password' => '', 'password' => '']], 'list' => [['current_password' => ['x']]], 'weak' => [['password' => 'weak']]]);

    it('stops after five wrong passwords', function () {
        $statuses = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            foreach (range(1, 7) as $i) {
                $reply = $browser->switched()->send('PUT', '/user/password', ['current_password' => $i === 7 ? LARAVEL_GO_WEB_PASSWORD : 'x', 'password' => 'y'], ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']), 'Accept' => 'application/json']);
                $browser->log = array_slice($browser->log, 0, -1);
                $statuses[] = $reply->status;
            }

            return $statuses;
        });
        expect($statuses)->toBe([422, 422, 422, 422, 422, 429, 429]);
    });

    it('is forced on an account with a temporary password', function (string $user, array $form, string $query = '?ui=svelte') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $query) {
            $browser->login($user);
            $browser->visit('/force-password-reset');
            $browser->outside(http: LARAVEL_GO_WEB_SAFE_PASSWORD);
            $browser->post("/force-password-reset$query", ['password' => LARAVEL_GO_WEB_NEW_PASSWORD, 'password_confirmation' => LARAVEL_GO_WEB_NEW_PASSWORD, ...$form], ['X-Inertia' => 'true', 'X-Requested-With' => 'XMLHttpRequest']);
            $browser->visit('/force-password-reset');
        });
    })->with([
        'changed' => ['forced', []], 'weak' => ['forced', ['password' => 'weak']], 'one error' => ['forced', ['password_confirmation' => 'x'], ''], 'two errors' => ['forced', ['password' => 'abcdefgh1']],
        'nothing' => ['forced', ['password' => '']], 'list' => ['forced', ['password' => ['a']]], 'not forced' => ['owner', []],
    ]);
});

describe('sign-in email verification', function () {
    $link = function (int $id, string $email, int $expires = 3600, string $change = '', ?string $key = null): string {
        static $now = null;
        $path = "/email/verify/$id/".hash('sha256', $email).'?expires='.(($now ??= time()) + $expires);

        return $path.'&signature='.hash_hmac('sha256', LaravelGoWebLab::ORIGIN.$path.$change, $key ?? config('app.key'));
    };

    it('accepts only a signed link for the signed-in user', function (Closure $path, int $status) use ($link) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($path, $status, $link) {
            DB::table('users')->update(['email_verified_at' => null]);
            $browser->login();
            // The link has no ?ui=, because the signature covers the query.
            $browser->setCookie('coolify_ui_stack', 'svelte');
            expect($browser->get($path($link, $lab->ids['users']))->status)->toBe($status)
                ->and(DB::table('users')->whereNotNull('email_verified_at')->count())->toBe($status === 302 ? 1 : 0);
        });
    })->with([
        'valid' => [fn ($link, $ids) => $link($ids['owner'], 'owner@coolify.test'), 302], 'expired' => [fn ($link, $ids) => $link($ids['owner'], 'owner@coolify.test', -5), 403],
        'other user' => [fn ($link, $ids) => $link($ids['member'], 'member@coolify.test'), 403], 'old address' => [fn ($link, $ids) => $link($ids['owner'], 'old@coolify.test'), 403],
        'wrong signature' => [fn ($link, $ids) => $link($ids['owner'], 'owner@coolify.test', 3600, 'x'), 403], 'more input' => [fn ($link, $ids) => $link($ids['owner'], 'owner@coolify.test').'&a=b', 403],
        'key before a rotation' => [fn ($link, $ids) => $link($ids['owner'], 'owner@coolify.test', key: LaravelGoWebLab::PREVIOUS_KEY), 302], 'expired with that key' => [fn ($link, $ids) => $link($ids['owner'], 'owner@coolify.test', -5, key: LaravelGoWebLab::PREVIOUS_KEY), 403],
        'unknown key' => [fn ($link, $ids) => $link($ids['owner'], 'owner@coolify.test', key: 'base64:other'), 403],
        'no signature' => [fn ($link, $ids) => strtok($link($ids['owner'], 'owner@coolify.test'), '?'), 403],
    ]);

    it('sends a new link every five minutes', function () {
        $mails = [];
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use (&$mails) {
            $sent = instanceMail($lab);
            $browser->login();
            $browser->post('/verify', [], ['Accept' => 'application/json']);
            $again = $browser->post('/verify', [], ['Accept' => 'application/json']);
            array_pop($browser->log);
            expect($again->status)->toBe(429)->and(json_decode($again->body)->toast->title)->toMatch('/^Too many requests\. Please try again in (300|29\d) seconds\.$/');
            $mails[$browser->runtime] = $sent(1);
        });
        $clean = fn (array $mails): string => preg_replace(['/expires=\d+/', '/signature=[0-9a-f]{64}/'], ['expires', 'signature'], json_encode($mails));
        expect(json_decode($clean($mails['go'])))->toEqual(json_decode($clean($mails['php'])))->and($mails['go'])->toHaveCount(1);
    });

    it('tells that no email can be sent', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            $browser->post('/verify', [], ['Accept' => 'application/json']);
        });
    });
});

describe('sign-in personal team', function () {
    it('gives a user without a team a personal one at the login', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user) {
            DB::table('team_user')->where('user_id', $lab->ids['users'][$user])->delete();
            $browser->login($user);
            $browser->visit('/projects');
        });
    })->with(['member', 'root']);

    it('gives a user who lost the last team a personal one', function (string $user, string $name) {
        // PHP does this too, but answers this one request with a 500.
        inGo(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $name) {
            $browser->login($user);
            DB::table('team_user')->where('user_id', $lab->ids['users'][$user])->delete();
            expect($browser->visit('/projects')->status)->toBe($user === 'root' ? 200 : 302)
                ->and(DB::table('team_user')->join('teams', 'teams.id', '=', 'team_id')->where('user_id', $lab->ids['users'][$user])->pluck('teams.name', 'role')->all())->toBe(['owner' => $name]);
        });
    })->with([['member', 'member Team'], ['root', 'Root Team']]);
});

describe('sign-in invitations', function () {
    it('open and join a team', function (string $user, array $values, array $account = [], bool $withToken = false, int $age = 0) {
        $created = now()->subSeconds($age);
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $values, $account, $withToken, $created) {
            $browser->random(['token']);
            [, $token] = invitationFor($lab, "$user@coolify.test", $values + ['created_at' => $created]);
            DB::table('users')->where('name', $user)->update(['marketing_emails' => false, ...$account]);
            $browser->login($user);
            $query = $withToken ? "&token=$token" : '';
            $browser->get("/invitations/invitation-one?ui=svelte$query");
            $browser->visit("/invitations/invitation-one?x=1$query");
            $browser->post("/invitations/invitation-one?ui=svelte$query");
            $browser->post("/invitations/invitation-one?ui=svelte$query");
        });
    })->with([
        'member' => ['member', []], 'admin' => ['member', ['role' => 'admin']], 'with access' => ['member', ['access' => [['scope' => 'project', 'uuid' => 'project-cars', 'levels' => ['read']]]]],
        'admin with access' => ['member', ['role' => 'admin', 'access' => []]], 'already a member' => ['owner', []], 'expired' => ['member', [], [], false, 3 * 86400 + 60], 'almost expired' => ['member', [], [], false, 3 * 86400 - 60],
        'invited account' => ['member', [], ['created_by_invitation' => true]], 'invited account with the link' => ['member', [], ['created_by_invitation' => true], true], 'forced password' => ['forced', []],
    ]);

    it('are only for the invited user', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) {
            invitationFor($lab, 'member@coolify.test');
            invitationFor($lab, 'nobody@coolify.test', ['uuid' => 'invitation-two']);
            $browser->submitLogin('guarded');
            $browser->login('granted');
            foreach (['one', 'two', 'three'] as $name) {
                expect($browser->get("/invitations/invitation-$name?ui=svelte")->status)->toBe($name === 'one' ? 400 : 404);
                expect($browser->post("/invitations/invitation-$name?ui=svelte")->status)->toBe($name === 'one' ? 400 : 404);
            }
        });
    });

    it('sign in with the link of a new account once', function (array $values, ?string $signedIn = null, array $account = [], int $age = 0, string $password = LARAVEL_GO_WEB_PASSWORD, bool $accepted = true) {
        $created = now()->subSeconds($age);
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($values, $signedIn, $account, $created, $password, $accepted) {
            $browser->random(['token']);
            DB::table('users')->where('name', 'member')->update(['email_verified_at' => null, 'force_password_reset' => true, 'created_by_invitation' => true, ...$account]);
            [, $token] = invitationFor($lab, 'member@coolify.test', $values + ['created_at' => $created], $password);
            $signedIn ? $browser->login($signedIn) : guestSession($browser);
            $browser->get('/auth/link?ui=svelte&token='.urlencode($token));
            $planted = $browser->sessionId();
            $reply = $browser->post('/auth/link?ui=svelte', ['token' => $token]);
            expect(strtok($reply->location(), '?'))->toBe(LaravelGoWebLab::ORIGIN.($accepted ? '' : '/login'));
            if ($accepted) {
                expect($browser->sessionId())->not->toBe($planted)->and($lab->rawSession($planted))->toBeNull();
            }
            $browser->visit('/force-password-reset');
            // The link works only once.
            $other = guestSession(new LaravelGoWebBrowser($lab, $browser->runtime));
            expect($other->post('/auth/link', ['token' => $token])->location())->toContain('/login');
        });
    })->with([
        'copied link' => [[]], 'emailed link' => [['via' => 'email']], 'in the session of another user' => [[], 'owner'], 'admin' => [['role' => 'admin']],
        'expired' => [[], null, [], 3 * 86400 + 60, LARAVEL_GO_WEB_PASSWORD, false], 'password changed' => [[], null, [], 0, 'other', false],
        'verified' => [['via' => 'email'], null, ['email_verified_at' => '2026-01-01 00:00:00']],
    ]);

    it('refuse a link that is not in an invitation', function (Closure $token) {
        $token = value($token);
        // PHP answers a list with a server error.
        (is_array($token) ? inGo(...) : inBothRuntimes(...))(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($token) {
            invitationFor($lab, 'member@coolify.test', [], LARAVEL_GO_WEB_PASSWORD);
            guestSession($browser)->get('/auth/link?ui=svelte&'.http_build_query(['token' => $token]));
            expect($browser->post('/auth/link?ui=svelte', ['token' => $token])->location())->toContain('/login');
            $browser->visit('/login');
        });
    })->with([
        'nothing' => [fn () => ''], 'text' => [fn () => 'abc'], 'list' => [fn () => ['a']], 'own link' => [fn () => Crypt::encryptString('member@coolify.test@@@invitation-one@@@'.LARAVEL_GO_WEB_PASSWORD)],
        'no parts' => [fn () => Crypt::encryptString('member@coolify.test')], 'unknown account' => [fn () => Crypt::encryptString('nobody@coolify.test@@@x@@@y')],
    ]);

    it('limit the attempts with a link', function () {
        $statuses = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            guestSession($browser);
            foreach (range(1, 6) as $i) {
                $statuses[] = $browser->switched()->post('/auth/link', ['token' => 'x'])->status;
            }
            $browser->log = [];

            return $statuses;
        });
        expect($statuses)->toBe([302, 302, 302, 302, 302, 429]);
    });
});

describe('sign-in two-factor authentication', function () {
    $call = fn (LaravelGoWebBrowser $browser, string $method, string $path, array $form = [], array $headers = []) => $browser->send($method, $path, $form, ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']), ...$headers]);

    it('is set up, confirmed and turned off', function (array $headers) use ($call) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($call, $headers) {
            freshTwoFactorStep();
            $browser->random(['two_factor_secret', 'secretKey', 'two_factor_recovery_codes']);
            $browser->login('strict');
            $browser->visit('/two-factor-required');
            $call($browser, 'POST', '/user/two-factor-authentication', [], $headers);
            $browser->post('/user/confirm-password', ['password' => LARAVEL_GO_WEB_PASSWORD]);
            foreach (['qr-code', 'secret-key', 'recovery-codes'] as $path) {
                $browser->get("/user/two-factor-$path", ['Accept' => 'application/json']);
            }
            $call($browser, 'POST', '/user/two-factor-authentication', [], $headers);
            $id = $lab->ids['users']['strict'];
            expect(decrypt(DB::table('users')->where('id', $id)->value('two_factor_secret')))->toMatch('/^[A-Z2-7]{16}$/')
                ->and(json_decode(decrypt(DB::table('users')->where('id', $id)->value('two_factor_recovery_codes'))))->toHaveCount(8)->each->toMatch('/^[A-Za-z0-9]{10}-[A-Za-z0-9]{10}$/');
            // The rest of the setup uses a known secret, so that the pages are equal.
            DB::table('users')->where('id', $id)->update(['two_factor_secret' => encrypt(LARAVEL_GO_WEB_SECRET), 'two_factor_recovery_codes' => encrypt('["recovery-one-1"]')]);
            $browser->visit('/two-factor-required');
            foreach (['qr-code', 'secret-key', 'recovery-codes'] as $path) {
                $browser->get("/user/two-factor-$path", ['Accept' => 'application/json']);
            }
            $call($browser, 'POST', '/user/two-factor-authentication', [], $headers);
            foreach (['', '000000', twoFactorCode()] as $code) {
                $call($browser, 'POST', '/user/confirmed-two-factor-authentication', ['code' => $code], $headers);
                $browser->visit('/two-factor-required');
            }
            $browser->visit('/two-factor-required');
            $call($browser, 'POST', '/user/two-factor-recovery-codes', [], $headers);
            $call($browser, 'DELETE', '/user/two-factor-authentication', [], $headers);
            $call($browser, 'DELETE', '/user/two-factor-authentication', [], $headers);
            $call($browser, 'POST', '/user/two-factor-authentication', ['force' => '1'], $headers);
        });
    })->with(['form' => [[]], 'json' => [['Accept' => 'application/json']]]);

    it('lets a member open another team', function (string $user, string $team) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $team) {
            DB::table('team_user')->insert([['user_id' => $lab->ids['users']['strict'], 'team_id' => $lab->ids['teams']['garage'], 'role' => 'member']]);
            DB::table('users')->where('name', 'strict')->update(['current_team_id' => $lab->ids['teams']['strict']]);
            $browser->login($user);
            $browser->visit('/two-factor-required');
            $browser->post('/two-factor-required/switch-team', ['team_id' => $lab->ids['teams'][$team] ?? $team]);
            $browser->get('/projects?ui=svelte');
        });
    })->with(['strict', 'owner'])->with(['garage', 'strict', 'bakery', '']);

    it('changes on the profile page with the password', function (string $user, array $form, bool $confirmed = false) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $confirmed) {
            instanceSettingsOf(['disable_two_step_confirmation' => true]);
            $browser->random(['two_factor_secret', 'two_factor_recovery_codes']);
            $browser->login($user);
            if ($confirmed) {
                $browser->post('/user/confirm-password', ['password' => LARAVEL_GO_WEB_PASSWORD]);
            }
            foreach (['recovery-codes', 'disable', 'enable'] as $change) {
                $browser->post("/profile/two-factor/$change", $form, ['Accept' => 'application/json', 'Referer' => LaravelGoWebLab::ORIGIN.'/profile?ui=svelte']);
            }
        });
    })->with(['member', 'sso'])->with(['right' => [['password' => LARAVEL_GO_WEB_PASSWORD]], 'wrong' => [['password' => 'x']], 'nothing' => [[]], 'confirmed before' => [[], true]]);
});
