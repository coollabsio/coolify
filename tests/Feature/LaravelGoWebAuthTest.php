<?php

/**
 * Compares signed-in web requests of PHP with backend/cmd/web. Run it with scripts/test-laravel-go-web.
 */
use App\Enums\Role;
use App\Models\Team;
use App\Support\Reicons;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\MessageBag;
use Illuminate\Support\ViewErrorBag;
use PragmaRX\Google2FA\Google2FA;
use Tests\Support\LaravelGoShard;

require_once __DIR__.'/../Support/LaravelGoWeb/fixtures.php';
require_once __DIR__.'/../Support/LaravelGoWeb/manifest.php';
require_once __DIR__.'/../Support/LaravelGoWeb/lab.php';

const LARAVEL_GO_WEB_CHANGED_PASSWORD = '$2y$04$r9jmBeta5WEoMX6fdLkkDewgobuUv/.j1LTtKQL4Kx5sryp.XG9hm';

beforeEach(function () {
    if (! getenv('LARAVEL_GO_WEB_BINARY')) {
        $this->markTestSkipped('Run scripts/test-laravel-go-web.');
    }
});

/** A request that only Go answers in this way. */
function inGo(Closure $scenario): mixed
{
    $lab = LaravelGoWebLab::get();
    $lab->reset();

    return $scenario(new LaravelGoWebBrowser($lab, 'go'), $lab);
}

function twoFactorCode(int $steps = 0): string
{
    $google = new Google2FA;

    return $google->oathTotp(LARAVEL_GO_WEB_SECRET, $google->getTimestamp() + $steps);
}

/** Waits when the 30 seconds of a code are almost over. */
function freshTwoFactorStep(): void
{
    if (time() % 30 > 24) {
        usleep((30 - time() % 30) * 1_000_000);
    }
}

describe('generated files', function () {
    it('has the current routes and the current root view', function () {
        $lab = LaravelGoWebLab::get();
        $lab->reset();
        $browser = new LaravelGoWebBrowser($lab, 'php');
        $browser->login();
        $files = [
            'bootstrap/web/generated.json' => laravelGoWebManifestJson(),
            'internal/webshell/root.html' => laravelGoWebRoot($browser->get('/projects?ui=svelte')->body),
            'internal/webshell/reicons.svg' => Reicons::sprite(),
        ];
        foreach ($files as $name => $content) {
            if (getenv('UPDATE_LARAVEL_GO_WEB')) {
                file_put_contents(base_path("backend/$name"), $content);
            }
            expect(file_get_contents(base_path("backend/$name")) === $content)
                ->toBeTrue("Run UPDATE_LARAVEL_GO_WEB=1 scripts/test-laravel-go-web --filter='generated files' and commit backend/$name.");
        }
    });
});

describe('shared props', function () {
    it('follow the settings and the team', function (string $user, Closure $change) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $change) {
            $change($lab);
            $browser->login($user);
            $browser->get('/projects?ui=svelte&cancelled=1&success=0');
            @unlink(getenv('LARAVEL_GO_WEB_DIR').'/storage/app/versions.json');
        });
    })->with(function () {
        $settings = fn (array $values): Closure => fn () => DB::table('instance_settings')->update($values);
        $versions = fn (array $versions, array $values = []): Closure => function () use ($versions, $values, $settings) {
            file_put_contents(getenv('LARAVEL_GO_WEB_DIR').'/storage/app/versions.json', json_encode(array_map(fn (string $version): array => ['coolify' => ['version' => $version]], $versions)));
            $settings(['new_version_available' => true, ...$values])();
        };

        return [
            'instance name' => ['root', $settings(['instance_name' => 'Ovens & <Co>'])],
            'theme' => ['root', $settings(['custom_theme' => '#FFF, abc123 000000 #6b16ed'])],
            'no confirmation' => ['owner', $settings(['disable_two_step_confirmation' => true, 'is_sponsorship_popup_enabled' => false])],
            'image CDN' => ['owner', function () use ($settings) {
                $settings(['image_cdn_url' => 'https://cdn.coolify.test/'])();
                DB::table('s3_storages')->insert(['id' => 7, 'uuid' => 'images', 'name' => 'Images', 'region' => 'eu', 'key' => 'x', 'secret' => 'x', 'bucket' => 'images', 'endpoint' => 'https://s3.coolify.test', 'team_id' => 0, 'is_usable' => true]);
                $image = ['avatar_path' => '/avatars/a.png', 'avatar_storage_type' => 's3', 'avatar_s3_storage_id' => 7];
                DB::table('users')->where('id', 1)->update($image);
                DB::table('teams')->where('name', 'Garage')->update($image);
                DB::table('projects')->where('uuid', 'project-blog')->update(['icon_storage_type' => 's3', 'icon_s3_storage_id' => 7]);
            }],
            'local avatar' => ['owner', fn () => DB::table('teams')->where('name', 'Bakery')->update(['avatar_path' => 'a.png'])],
            'notifications' => ['owner', fn () => DB::table('discord_notification_settings')->update(['discord_enabled' => true])],
            'SSO user' => ['guarded', fn () => DB::table('oauth_identities')->update(['user_id' => DB::table('users')->where('name', 'guarded')->value('id')])],
            'announcement' => ['owner', fn () => DB::table('user_changelog_reads')->delete()],
            'cached changelog count' => ['owner', fn (LaravelGoWebLab $lab) => $lab->redis()->set('pilot_database_pilot_cache_user_unread_changelog_count_1', '12')],
            'cached weak keys' => ['owner', fn (LaravelGoWebLab $lab) => $lab->redis()->set('pilot_database_pilot_cache_team:1:has-weak-private-keys', 'b:1;')],
            'weak key' => ['owner', function (LaravelGoWebLab $lab) {
                static $key = null;
                $key === null && openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $key);
                DB::table('private_keys')->insert(['uuid' => 'weak', 'name' => 'weak', 'team_id' => 1, 'private_key' => $lab->encrypter()->encrypt($key, false), 'is_git_related' => false]);
            }],
            'weak GitHub App key' => ['owner', function (LaravelGoWebLab $lab) {
                static $key = null;
                $key === null && openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $key);
                $id = DB::table('private_keys')->insertGetId(['uuid' => 'weak', 'name' => 'weak', 'team_id' => 1, 'private_key' => $lab->encrypter()->encrypt($key, false), 'is_git_related' => true]);
                DB::table('github_apps')->insert(['uuid' => 'app', 'name' => 'app', 'team_id' => 1, 'private_key_id' => $id, 'api_url' => 'x', 'html_url' => 'x']);
            }],
            'upgrade' => ['root', $versions(['stable' => '4.7.14', 'preview' => '4.8.0-beta.1', 'nightly' => '4.9.0-nightly.1'])],
            'older upgrade' => ['root', $versions(['stable' => '4.7.12'])],
            'preview upgrade' => ['root', $versions(['stable' => '4.7.14', 'preview' => '4.8.0-beta.10', 'nightly' => '4.9.0'], ['update_channel' => 'preview'])],
            'nightly upgrade' => ['root', $versions(['stable' => '4.8.0', 'preview' => '4.8.0-rc.1', 'nightly' => '4.8.0-nightly.2'], ['update_channel' => 'nightly'])],
            'left preview' => ['root', $versions(['stable' => '4.7.12', 'preview' => '4.8.0-beta.1'], ['update_channel' => 'stable', 'previous_update_channel' => 'preview'])],
            'custom channel' => ['root', $versions(['stable' => '4.8.0'], ['update_channel' => 'custom', 'update_custom_tag' => 'pr-1'])],
        ];
    });

    it('answer partial reloads, old assets and flash data', function () {
        [$partial, $old, $bag] = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) {
            $browser->login();
            $flash = function () use ($browser, $lab) {
                $data = $lab->rawSession($browser->sessionId());
                $errors = (new ViewErrorBag)->put('default', new MessageBag(['name' => ['First.', 'Second.'], 'email' => ['Bad <b>.']]));
                $lab->writeSession($browser->sessionId(), [...$data, 'errors' => $errors, 'inertia' => ['flash_data' => ['toast' => ['type' => 'error', 'title' => '<Error>']]],
                    '_flash' => ['old' => [], 'new' => ['errors', 'inertia.flash_data']]]);
            };
            $only = ['X-Inertia-Partial-Component' => 'Project/Index'];
            $partial = $browser->visit('/projects', [...$only, 'X-Inertia-Partial-Data' => 'viewMode,auth.team,urls.store'])->page();
            $browser->visit('/projects', [...$only, 'X-Inertia-Partial-Except' => 'nav,projects,auth.user']);
            $browser->visit('/projects', ['X-Inertia-Partial-Component' => 'Other', 'X-Inertia-Partial-Data' => 'viewMode']);
            $flash();
            $old = $browser->visit('/projects?b=2&a=1', ['X-Inertia-Version' => 'old']);
            $browser->visit('/projects');
            $browser->visit('/projects');
            $flash();
            $browser->get('/projects?ui=svelte');
            $browser->visit('/projects');
            $flash();
            $bag = $browser->visit('/projects', ['X-Inertia-Error-Bag' => 'create'])->page();

            return [$partial, $old, $bag];
        });
        expect(array_keys((array) $partial->props))->toBe(['errors', 'auth', 'viewMode', 'urls'])
            ->and($old->status)->toBe(409)->and($old->header('X-Inertia-Location'))->toBe('http://coolify.test/projects?a=1&b=2'.(getenv('COOLIFY_GO_ONLY') === 'true' ? '' : '&ui=svelte'))
            ->and($bag->props->errors->create->name)->toBe('First.');
    });
});

describe('session', function () {
    it('moves between PHP and Go and keeps what each one stored', function (string $first) {
        $lab = LaravelGoWebLab::get();
        $lab->reset();
        $browser = new LaravelGoWebBrowser($lab, $first);
        $browser->login('owner');
        $id = $browser->sessionId();
        $values = ['list' => [1, 'zwölf', null, true, 1.5, ['a' => ['b' => 'c']]], 'time' => now()->toImmutable(), 'things' => collect([new ArrayObject([1])]), 'enum' => Role::ADMIN, 5 => 'number'];
        $lab->writeSession($id, [...$lab->rawSession($id), 'kept' => $values]);
        foreach (['go', 'php', 'go', 'go', 'php'] as $runtime) {
            expect($browser->on($runtime)->visit('/projects')->page()->props->auth->user->name)->toBe('owner');
            expect($browser->sessionId())->toBe($id);
            expect(serialize($lab->rawSession($id)['kept']))->toBe(serialize($values));
        }
        expect(DB::table('sessions')->where('user_id', 1)->count())->toBe(1);
        expect($browser->on('go')->post('/logout?ui=svelte')->status)->toBe(302);
        expect($browser->on('php')->get('/projects?ui=svelte')->location())->toContain('/login');
    })->with(['php', 'go']);

    it('is not opened by a foreign or old id', function () {
        $status = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) {
            $browser->login();
            $id = $browser->sessionId();
            $name = 'coolify_session_http';
            $cookie = $browser->cookies[$name];
            $statuses = [];
            $sealed = json_decode(base64_decode(rawurldecode($cookie)), true);
            $flip = fn (string $part): string => rawurlencode(base64_encode(json_encode([...$sealed, $part => strrev($sealed[$part])])));
            // An id without encryption, changed cookies, an unknown id, and a value that belongs to another cookie.
            foreach ([$id, 'x', $flip('mac'), $flip('value'), $flip('iv'), rawurlencode(base64_encode(json_encode([...$sealed, 'mac' => '']))), substr($cookie, 0, 40)] as $value) {
                $browser->cookies[$name] = $value;
                $statuses[] = $browser->get('/projects?ui=svelte')->status;
            }
            $browser->setCookie($name, str_repeat('a', 40));
            $statuses[] = $browser->get('/projects?ui=svelte')->status;
            $browser->setCookie('other', $id);
            $browser->cookies[$name] = $browser->cookies['other'];
            unset($browser->cookies['other']);
            $statuses[] = $browser->get('/projects?ui=svelte')->status;
            $browser->cookies = [$name => $cookie];
            DB::table('sessions')->where('id', $id)->update(['last_activity' => time() - 60 * 10080 - 5]);
            $statuses[] = $browser->get('/projects?ui=svelte')->status;

            return $statuses;
        });
        expect($status)->toBe(array_fill(0, 10, 302));
    });

    it('is not saved again by a request that ends after the logout', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            $id = $browser->sessionId();
            // The PHP server answers one request at a time, so this does what the logout does.
            $browser->during(fn () => DB::table('sessions')->where('id', $id)->delete());
            expect(DB::table('sessions')->where('id', $id)->exists())->toBeFalse()->and(DB::table('sessions')->whereNotNull('user_id')->exists())->toBeFalse();
        });
    });

    it('stays unreadable for Go when a value has an unknown form', function () {
        inGo(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) {
            $browser->login();
            $payload = base64_encode($lab->encrypter()->encrypt('a:1:{s:1:"x";C:11:"ArrayObject":21:{x:i:0;a:0:{};m:a:0:{}}}'));
            DB::table('sessions')->where('id', $browser->sessionId())->update(['payload' => $payload]);
            $reply = $browser->visit('/projects');
            if (getenv('COOLIFY_GO_ONLY') === 'true') {
                // No PHP can read it either, so the user signs in again.
                expect($reply->location())->toBe(LaravelGoWebLab::ORIGIN.'/login');

                return;
            }
            expect($reply->status)->toBe(501)->and($reply->header('X-Coolify-Runtime'))->toBe('unported')->and($reply->setCookies)->toBe([])
                ->and(DB::table('sessions')->where('id', $browser->sessionId())->value('payload'))->toBe($payload);
        });
    });

    it('has other cookies and URLs behind an HTTPS proxy', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $https = ['X-Forwarded-Proto' => 'https', 'X-Forwarded-Host' => 'panel.coolify.test', 'X-Forwarded-Port' => '443', 'X-Forwarded-For' => '203.0.113.9, 10.0.0.1'];
            $browser->login();
            $browser->visit('/projects', $https);
            $browser->visit('/projects', ['X-Forwarded-Host' => 'panel.coolify.test:8443', 'X-Forwarded-Proto' => 'https']);
            $browser->visit('/projects', ['Host' => 'coolify.test:8000']);
        });
    });
});

describe('login', function () {
    it('opens a new session', function (string $user, array $form, array $headers) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $headers) {
            $runtime = $browser->runtime;
            $browser->on('php')->get('/login?ui=svelte');
            $before = $browser->sessionId();
            $token = $browser->cookies['XSRF-TOKEN-HTTP'];
            $browser->on($runtime)->post('/login?ui=svelte', ['email' => "$user@coolify.test", 'password' => LARAVEL_GO_WEB_PASSWORD, ...$form], $headers);
            // The id from before the login gives no access, so an attacker cannot plant one.
            expect($browser->sessionId())->not->toBe($before)->and(DB::table('sessions')->where('id', $before)->exists())->toBeFalse()
                ->and($browser->cookies['XSRF-TOKEN-HTTP'])->not->toBe($token);
            $browser->visit('/projects');
            $browser->switched()->visit('/projects');
        });
    })->with([
        'plain' => ['owner', [], []], 'upper case' => ['owner', ['email' => ' OWNER@coolify.test '], []], 'remember' => ['member', ['remember' => 'on'], []],
        'json' => ['owner', ['remember' => true], ['Content-Type' => 'application/json', 'Accept' => 'application/json']],
        'Inertia' => ['root', ['remember' => false], ['X-Inertia' => 'true', 'X-Requested-With' => 'XMLHttpRequest', 'Content-Type' => 'application/json']],
        'two teams' => ['undecided', [], []], 'forced password' => ['forced', [], []], 'needs 2FA' => ['strict', [], []], 'onboarding' => ['new', [], []],
    ]);

    it('refuses wrong credentials with one message', function (array $form, array $headers) {
        [$status, $duration] = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $headers) {
            $browser->on($browser->runtime)->submitLogin('owner', ['password' => 'wrong']);
            $start = hrtime(true);
            $reply = $browser->post('/login?ui=svelte', $form, $headers);
            $duration = hrtime(true) - $start;
            $browser->get('/projects?ui=svelte');

            return [$reply->status, $duration / 1e6];
        });
        if (trim(is_string($form['password'] ?? null) ? $form['password'] : '') !== '') {
            expect($duration)->toBeGreaterThan(195);
        }
    })->with([
        'wrong password' => [['email' => 'owner@coolify.test', 'password' => 'wrong']], 'unknown user' => [['email' => 'nobody@coolify.test', 'password' => LARAVEL_GO_WEB_PASSWORD]],
        'SSO user' => [['email' => 'sso@coolify.test', 'password' => LARAVEL_GO_WEB_PASSWORD, 'remember' => 'on']], 'empty password' => [['email' => 'owner@coolify.test', 'password' => '']],
        'empty' => [[]], 'spaces' => [['email' => '  ', 'password' => '   ']], 'arrays' => [['email' => ['a'], 'password' => ['b' => 'c']]], 'injection' => [['email' => "' OR 1=1 --", 'password' => 'x']],
        'kept input' => [['email' => 'nobody@coolify.test', 'password' => 'x', 'extra' => ['a' => ['b' => '1']], '_error_bag' => 'login']],
    ])->with(['form' => [[]], 'json' => [['Accept' => 'application/json']], 'Inertia' => [['X-Inertia' => 'true', 'X-Requested-With' => 'XMLHttpRequest']]]);

    it('sends a signed-in user away', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            $browser->post('/login?ui=svelte', ['email' => 'member@coolify.test', 'password' => LARAVEL_GO_WEB_PASSWORD]);
        });
    });

    it('counts attempts of both runtimes together', function () {
        $statuses = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $first = $browser->runtime;
            $browser->submitLogin('owner', ['password' => 'wrong']);
            $statuses = [];
            foreach (range(1, 6) as $i) {
                $statuses[] = $browser->switched()->post('/login?ui=svelte', ['email' => 'OWNER@coolify.test', 'password' => $i === 6 ? LARAVEL_GO_WEB_PASSWORD : 'wrong'])->status;
            }
            $browser->on($first);
            foreach ([['Accept' => 'application/json'], ['X-Inertia' => 'true'], ['X-Forwarded-For' => '198.51.100.7']] as $headers) {
                $statuses[] = $browser->post('/login?ui=svelte', ['email' => 'owner@coolify.test', 'password' => 'wrong'], $headers)->status;
            }
            $statuses[] = $browser->post('/login?ui=svelte', ['email' => 'member@coolify.test', 'password' => LARAVEL_GO_WEB_PASSWORD])->status;

            return $statuses;
        });
        expect($statuses)->toBe([302, 302, 302, 302, 429, 429, 429, 429, 429, 302]);
    });
});

describe('CSRF', function () {
    it('needs the token of the session', function (string $path) {
        $statuses = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($path) {
            $browser->login();
            $token = $lab->rawSession($browser->sessionId())['_token'];
            $header = rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']);
            $foreign = new LaravelGoWebBrowser($lab, 'php');
            $foreign->get('/login?ui=svelte');
            $form = ['password' => 'x', 'email' => 'x'];
            $statuses = [];
            foreach ([
                [[], ['X-XSRF-TOKEN' => null]],
                [['_token' => ''], ['X-XSRF-TOKEN' => null]],
                [['_token' => ['a']], ['X-XSRF-TOKEN' => null]],
                [['_token' => $lab->rawSession($foreign->sessionId())['_token']], ['X-XSRF-TOKEN' => null]],
                [[], ['X-XSRF-TOKEN' => rawurldecode($foreign->cookies['XSRF-TOKEN-HTTP'])]],
                [[], ['X-XSRF-TOKEN' => $token]],
                [[], ['X-XSRF-TOKEN' => null, 'X-CSRF-TOKEN' => 'x', 'Accept' => 'application/json']],
                [[], ['X-XSRF-TOKEN' => null, 'X-Inertia' => 'true']],
            ] as [$fields, $headers]) {
                $statuses[] = $browser->post($path, [...$form, ...$fields], $headers)->status;
            }
            $browser->post($path, [...$form, '_token' => $token], ['X-XSRF-TOKEN' => null]);
            $browser->post($path, $form, ['X-XSRF-TOKEN' => null, 'X-CSRF-TOKEN' => $token]);
            $browser->post($path, $form, ['X-XSRF-TOKEN' => $header]);

            return $statuses;
        });
        expect(array_unique($statuses))->toBe([419]);
    })->with(['/user/confirm-password?ui=svelte', '/logout?ui=svelte']);

    it('is not skipped with another method', function () {
        inGo(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            foreach (['GET', 'HEAD', 'OPTIONS'] as $method) {
                expect($browser->post('/logout?ui=svelte', ['_method' => $method], ['X-XSRF-TOKEN' => null])->status)->toBe(419);
                expect($browser->post('/logout?ui=svelte', [], ['X-XSRF-TOKEN' => null, 'X-HTTP-Method-Override' => $method])->status)->toBe(419);
            }
            expect($browser->visit('/projects')->status)->toBe(200);
        });
    });

    it('does not open a remember-me login', function () {
        inGo(function (LaravelGoWebBrowser $browser) {
            $browser->login('owner', ['remember' => 'on']);
            $browser->forgetSession();
            $browser->post('/logout?ui=svelte', [], ['X-XSRF-TOKEN' => null]);
            expect($browser->session()['user_id'])->toBeNull()->and(DB::table('users')->where('id', 1)->value('remember_token'))->not->toBeNull();
        });
    });
});

describe('redirects', function () {
    it('return to the page that a guest asked for', function () {
        $location = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->get('/project/project-shop?view=grid&ui=svelte&a[]=1&a[]=2&b=%2F');
            $browser->visit('/projects');
            $browser->get('/project/project-shop?ui=svelte');

            return $browser->post('/login?ui=svelte', ['email' => 'owner@coolify.test', 'password' => LARAVEL_GO_WEB_PASSWORD])->location();
        });
        expect($location)->toStartWith('http://coolify.test/project/project-shop');
    });

    it('never leave the instance in Go', function (string $target) {
        inGo(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($target) {
            $runtime = $browser->runtime;
            $browser->on('php')->get('/login?ui=svelte');
            $lab->writeSession($browser->sessionId(), [...$lab->rawSession($browser->sessionId()), 'url' => ['intended' => $target], '_previous' => ['url' => $target]]);
            $refused = $browser->on($runtime)->post('/login?ui=svelte', ['email' => 'owner@coolify.test', 'password' => 'x'], ['Referer' => $target]);
            $accepted = $browser->post('/login?ui=svelte', ['email' => 'owner@coolify.test', 'password' => LARAVEL_GO_WEB_PASSWORD]);
            foreach ([$refused, $accepted] as $reply) {
                expect($reply->location())->toMatch('~^http://coolify\.test(?=[/?]|$)~');
            }
        });
    })->with(['https://evil.test/', '//evil.test', 'http://coolify.test@evil.test/', 'http://coolify.test.evil.test', 'javascript:alert(1)', 'http://coolify.test\\@evil.test', '/\\evil.test', 'http://coolify.test:81/']);
});

describe('remember me', function () {
    it('signs in without a session until the token or the password changes', function () {
        $statuses = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $runtime = $browser->runtime;
            $browser->login('owner', ['remember' => 'on']);
            $name = collect($browser->cookies)->keys()->first(fn (string $name): bool => str_starts_with($name, 'remember_web_'));
            [$cookie, $value] = [$browser->cookies[$name], $browser->cookie($name)];
            $statuses = [];
            $attempt = function (string $value) use ($browser, $name, &$statuses) {
                $browser->cookies = [];
                $value === '' ?: $browser->setCookie($name, $value);
                $statuses[] = $browser->get('/projects?ui=svelte')->status;
            };
            $attempt($value);
            [$id, $token, $hash] = explode('|', $value);
            foreach (['', "0|$token|$hash", "$id|x|$hash", "$id|$token|x", "$id|$token", "$id||$hash", "$id|$token|", 'x', "999|$token|$hash"] as $bad) {
                $attempt($bad);
            }
            $browser->cookies = [$name => $cookie];
            $browser->switched()->get('/projects?ui=svelte');
            $browser->on($runtime);
            DB::table('users')->where('id', 1)->update(['password' => LARAVEL_GO_WEB_CHANGED_PASSWORD]);
            $attempt($value);

            return $statuses;
        });
        expect($statuses)->toBe([200, ...array_fill(0, 10, 302)]);
    });

    it('ends with the logout', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login('owner', ['remember' => 'on']);
            $cookies = $browser->cookies;
            $browser->post('/logout?ui=svelte');
            expect(array_keys($browser->cookies))->toBe(['XSRF-TOKEN-HTTP', 'coolify_session_http']);
            $browser->cookies = $cookies;
            $browser->get('/projects?ui=svelte');
            $browser->cookies = array_diff_key($cookies, ['coolify_session_http' => 1]);
            expect($browser->get('/projects?ui=svelte')->status)->toBe(302);
        });
    });
});

it('logs out', function (array $headers) {
    inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($headers) {
        $browser->login();
        $browser->post('/logout?ui=svelte', [], $headers);
        $browser->post('/logout?ui=svelte', [], $headers);
        $browser->get('/projects?ui=svelte');
    });
})->with(['form' => [[]], 'json' => [['Accept' => 'application/json']], 'Inertia' => [['X-Inertia' => 'true']]]);

describe('two-factor challenge', function () {
    it('accepts a code once', function (array $headers) {
        freshTwoFactorStep();
        $statuses = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($headers) {
            $browser->submitLogin('guarded', ['remember' => 'on']);
            $browser->visit('/projects');
            $browser->post('/two-factor-challenge?ui=svelte', ['code' => '000000'], $headers);
            $browser->post('/two-factor-challenge?ui=svelte', ['code' => twoFactorCode()], $headers);
            $statuses = [$browser->visit('/projects')->status];
            foreach (['php', 'go'] as $runtime) {
                $again = new LaravelGoWebBrowser($browser->lab, $browser->runtime);
                $again->submitLogin('guarded');
                $again->on($runtime)->post('/two-factor-challenge?ui=svelte', ['code' => twoFactorCode()]);
                $statuses[] = $again->visit('/projects')->status;
            }

            return $statuses;
        });
        expect($statuses)->toBe([200, 302, 302]);
    })->with(['form' => [[]], 'json' => [['Accept' => 'application/json']]]);

    it('refuses codes outside the window and a second use of the next code', function () {
        freshTwoFactorStep();
        inGo(function (LaravelGoWebBrowser $browser) {
            foreach ([[-2, false], [2, false], [1, true], [1, false], [0, true]] as [$steps, $accepted]) {
                $browser->cookies = [];
                $browser->submitLogin('guarded');
                $browser->post('/two-factor-challenge?ui=svelte', ['code' => twoFactorCode($steps)]);
                expect($browser->session()['user_id'] !== null)->toBe($accepted, "step $steps");
            }
        });
    });

    it('accepts a recovery code once', function () {
        $statuses = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $statuses = [];
            foreach (['recovery-two-2', 'recovery-two-2', 'recovery-one-1', ''] as $code) {
                $browser->cookies = [];
                $browser->submitLogin('guarded');
                $browser->post('/two-factor-challenge?ui=svelte', ['recovery_code' => $code]);
                $statuses[] = $browser->session()['user_id'] !== null;
            }

            return $statuses;
        });
        expect($statuses)->toBe([true, false, true, false]);
    });

    it('accepts a code for one of several requests at the same time', function (Closure $form) {
        freshTwoFactorStep();
        inGo(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($form) {
            $browsers = array_map(fn (): LaravelGoWebBrowser => new LaravelGoWebBrowser($lab, 'go'), range(1, 4));
            foreach ($browsers as $browser) {
                $browser->submitLogin('guarded');
            }
            LaravelGoWebBrowser::together($browsers, '/two-factor-challenge?ui=svelte', $form());
            expect(DB::table('sessions')->whereNotNull('user_id')->count())->toBe(1);
        });
    })->with(['code' => [fn (): array => ['code' => twoFactorCode()]], 'recovery code' => [fn (): array => ['recovery_code' => 'recovery-one-1']]]);

    it('needs a pending login', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $runtime = $browser->runtime;
            $browser->on('php')->get('/login?ui=svelte');
            $browser->on($runtime);
            foreach ([['code' => '123456'], ['recovery_code' => 'x'], ['code' => ['x']], []] as $form) {
                $browser->post('/two-factor-challenge?ui=svelte', $form);
                $browser->post('/two-factor-challenge?ui=svelte', $form, ['Accept' => 'application/json']);
            }
        });
    });

    it('ends when the password changes', function () {
        freshTwoFactorStep();
        $user = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->submitLogin('guarded');
            DB::table('users')->where('name', 'guarded')->update(['password' => LARAVEL_GO_WEB_CHANGED_PASSWORD]);
            $browser->post('/two-factor-challenge?ui=svelte', ['code' => twoFactorCode()]);
            DB::table('users')->where('name', 'guarded')->update(['password' => null]);

            return $browser->session()['user_id'];
        });
        expect($user)->toBeNull();
    });

    it('limits the attempts', function () {
        $status = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->submitLogin('guarded');
            foreach (range(1, 6) as $i) {
                $status = $browser->switched()->post('/two-factor-challenge?ui=svelte', ['code' => '000000'])->status;
            }

            return $status;
        });
        expect($status)->toBe(429);
    });
});

it('confirms the password', function (string $user) {
    inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
        $browser->login($user);
        $status = fn () => $browser->get('/user/confirmed-password-status', ['Accept' => 'application/json']);
        $status();
        foreach (['wrong', '', ['x']] as $password) {
            $browser->post('/user/confirm-password?ui=svelte', ['password' => $password], ['Referer' => 'http://coolify.test/user/confirm-password?ui=svelte']);
            $browser->post('/user/confirm-password?ui=svelte', ['password' => $password], ['Accept' => 'application/json']);
        }
        $status();
        $browser->visit('/projects');
        $browser->post('/user/confirm-password?ui=svelte', ['password' => LARAVEL_GO_WEB_PASSWORD]);
        $status();
        $browser->visit('/projects');
        $browser->get('/user/confirmed-password-status?seconds=-5', ['Accept' => 'application/json']);
        $browser->post('/user/confirm-password?ui=svelte', ['password' => LARAVEL_GO_WEB_PASSWORD], ['Accept' => 'application/json']);
    });
})->with(['owner', 'sso']);

describe('team', function () {
    it('is chosen, reset or required before a page', function (string $user, array $headers) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $headers) {
            $browser->login($user);
            $browser->get('/projects?ui=svelte', $headers);
            $browser->visit('/project/project-shop', $headers);
        });
    })->with(['undecided', 'forced', 'strict', 'new'])->with(['page' => [[]], 'json' => [['Accept' => 'application/json']]]);

    it('is left when the membership ends', function () {
        $team = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            DB::table('team_user')->where('user_id', 1)->where('team_id', 1)->delete();
            $browser->visit('/project/project-shop');

            return $browser->visit('/projects')->page()->props->auth->team->name;
        });
        expect($team)->toBe('Garage');
    });

    it('keeps a switch that another request made in the meantime', function () {
        $team = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) {
            $browser->login();
            // The PHP server answers one request at a time, so this writes what the other request writes.
            $id = $browser->sessionId();
            $browser->during(fn () => $lab->writeSession($id, [...$lab->rawSession($id), 'currentTeam' => Team::find(2)]));

            return $browser->session()['data']['currentTeam'];
        });
        expect($team)->toBe(2);
    });
});

it('leaves to PHP what it cannot answer', function () {
    inGo(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) {
        $browser->login();
        $row = DB::table('sessions')->where('id', $browser->sessionId())->first();
        $unported = function (LaravelGoWebReply $reply) use ($browser, $row) {
            expect($reply->status)->toBe(501)->and($reply->header('X-Coolify-Runtime'))->toBe('unported')->and($reply->setCookies)->toBe([]);
            expect(DB::table('sessions')->where('id', $browser->sessionId())->first())->toEqual($row);
        };
        $unported($browser->get('/projects'));
        $unported($browser->get('/projects?ui=livewire'));
        $lab->redis()->set('pilot_database_pilot_cache_illuminate:foundation:down', 's:0:"";');
        $unported($browser->get('/projects'));
    });
})->skip(getenv('COOLIFY_GO_ONLY') === 'true', 'Without PHP, Go answers all requests');

it('answers everything itself without PHP', function () {
    inGo(function (LaravelGoWebBrowser $browser) {
        $browser->login();
        expect($browser->get('/projects?ui=livewire')->page()->component)->toBe('Project/Index')
            ->and($browser->get('/projects', ['Accept' => 'text/html'])->status)->toBe(200);
        foreach (['/api', '/api/v1/projects', '/horizon', '/horizon/api/stats', '/livewire/livewire.js', '/sanctum/csrf-cookie', '/mcp'] as $path) {
            $reply = $browser->get($path);
            expect([$path, $reply->status, $reply->header('X-Coolify-Runtime')])->toBe([$path, 404, null])
                ->and($reply->page()->component)->toBe('Error');
        }
        expect($browser->post('/livewire/update')->status)->toBe(404);
    });
})->skip(getenv('COOLIFY_GO_ONLY') !== 'true', 'Set COOLIFY_GO_ONLY=true');

it('offers no classic interface without PHP', function () {
    inGo(function (LaravelGoWebBrowser $browser) {
        $browser->login('root');
        $browser->cookies['coolify_ui_stack'] = 'livewire';
        $page = $browser->get('/profile/appearance?ui=livewire')->page();
        expect($page->component)->toBe('Profile/Appearance')->and($page->props)->not->toHaveKeys(['interface', 'interfaceUrl'])->and($page->props->uiAlphaBadge)->toBeFalse()
            ->and($browser->post('/profile/appearance/interface', ['interface' => 'livewire'], ['Accept' => 'application/json'])->status)->toBe(404)
            ->and($browser->visit('/settings/workers')->page()->props->withoutHorizon)->toBeTrue();
    });
})->skip(getenv('COOLIFY_GO_ONLY') !== 'true', 'Set COOLIFY_GO_ONLY=true');

it('refuses an invalid host', function () {
    inGo(function (LaravelGoWebBrowser $browser) {
        foreach (['Host' => 'evil.test"><x', 'X-Forwarded-Host' => 'a b'] as $name => $value) {
            expect($browser->get('/login', [$name => $value])->status)->toBe(400);
        }
    });
});

// The pages of each area. Each file is a group, for example "page-settings". LARAVEL_GO_WEB_PAGES="settings,storage" loads
// only these files, and works when they use nothing of the other files.
// Without the script, the test suite does not load the thousands of cases, which would all be skipped.
$pages = getenv('LARAVEL_GO_WEB_PAGES') ? '{'.getenv('LARAVEL_GO_WEB_PAGES').'}' : '*';
$pages = getenv('LARAVEL_GO_WEB_BINARY') ? glob(__DIR__."/../Support/LaravelGoWeb/pages/{$pages}.php", GLOB_BRACE) : [];
$shard = LaravelGoShard::of($pages);
foreach ($pages as $file) {
    $area = basename($file, '.php');
    describe($area, function () use ($file) {
        require_once $file;
    })->group('pages', "page-$area", in_array($file, $shard, true) ? 'shard' : 'other-shard');
}
