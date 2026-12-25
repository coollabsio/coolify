<?php

use Illuminate\Support\Facades\DB;

// Coolify Cloud: LARAVEL_GO_WEB_CLOUD=1 scripts/test-laravel-go-web. PHP serves the subscription pages.
if (! getenv('LARAVEL_GO_WEB_CLOUD')) {
    return;
}

const CLOUD_PLANS = [
    'paid' => ['stripe_invoice_paid' => true],
    'cancelled' => ['stripe_invoice_paid' => true, 'stripe_cancel_at_period_end' => true],
    'cancelled and unpaid' => ['stripe_cancel_at_period_end' => true],
    'past due' => ['stripe_invoice_paid' => true, 'stripe_past_due' => true],
    'unpaid' => ['stripe_past_due' => true],
    'no plan' => null,
];

/** The subscription of a team. null is a team that never had one. */
function cloudPlan(LaravelGoWebLab $lab, ?array $plan, string $team = 'bakery'): void
{
    if ($plan !== null) {
        DB::table('subscriptions')->insert(['team_id' => $lab->ids['teams'][$team], 'stripe_customer_id' => "cus_$team", 'stripe_subscription_id' => "sub_$team", 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01', ...$plan]);
    }
}

function cloudKey(): string
{
    static $key;
    if ($key === null) {
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $key);
    }

    return $key;
}

describe('cloud plan', function () {
    it('opens the pages or the plans', function (string $plan, string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($plan, $user) {
            $browser->random(['privateKeyName', 'remoteServerName'], false);
            cloudPlan($lab, CLOUD_PLANS[$plan]);
            $browser->login($user);
            $browser->get('/?ui=svelte');
            foreach (['/projects', '/', '/team', '/profile', '/settings', '/admin', '/verify', '/invitations/unknown', '/onboarding', '/shell/search'] as $path) {
                $browser->visit($path);
            }
        });
    })->with(array_keys(CLOUD_PLANS))->with(['owner', 'member', 'root']);

    it('shows its popups', function (array $plan, array $team = [], string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($plan, $team, $user) {
            cloudPlan($lab, $plan);
            DB::table('teams')->where('id', $lab->ids['teams']['bakery'])->update($team);
            $browser->login($user);
            $browser->visit('/projects');
        });
    })->with([
        'too many servers' => [['stripe_invoice_paid' => true], ['custom_server_limit' => 1]],
        'too many servers as member' => [['stripe_invoice_paid' => true], ['custom_server_limit' => 1], 'member'],
        'enough servers' => [['stripe_invoice_paid' => true], ['custom_server_limit' => 100]],
        'past due' => [['stripe_invoice_paid' => true, 'stripe_past_due' => true], ['custom_server_limit' => 100]],
    ]);

    it('is decided after the email address', function (string $path, string $user, string $plan) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($path, $user, $plan) {
            $browser->random(['privateKeyName', 'remoteServerName'], false);
            cloudPlan($lab, CLOUD_PLANS[$plan]);
            DB::table('users')->update(['email_verified_at' => null]);
            $browser->login($user);
            $browser->visit($path);
        });
    })->with(['/projects', '/verify', '/profile', '/settings', '/admin', '/invitations/unknown', '/onboarding'])->with(['owner', 'root'])->with(['paid', 'no plan']);

    it('comes before the onboarding', function (?array $plan, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($plan, $path) {
            $browser->random(['privateKeyName', 'remoteServerName'], false);
            cloudPlan($lab, $plan, 'new');
            $browser->login('new');
            $browser->visit($path);
        });
    })->with(['paid' => [['stripe_invoice_paid' => true]], 'no plan' => [null]])->with(['/projects', '/onboarding', '/invitations/unknown', '/verify']);

    it('belongs to the open team', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) {
            cloudPlan($lab, ['stripe_invoice_paid' => true], 'garage');
            $browser->login('owner');
            $browser->visit('/projects');
            $browser->visit('/project/project-cars');
            $browser->visit('/projects');
        });
    });
});

describe('cloud registration', function () {
    it('sends the email that proves the address', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            instanceSettingsOf(['is_registration_enabled' => true]);
            guestSession($browser)->outside(http: LARAVEL_GO_WEB_SAFE_PASSWORD);
            $browser->post('/register?ui=svelte', ['name' => 'Zoe', 'email' => 'zoe@example.com', 'password' => LARAVEL_GO_WEB_NEW_PASSWORD, 'password_confirmation' => LARAVEL_GO_WEB_NEW_PASSWORD]);
            $browser->visit('/projects');
            $browser->visit('/verify');
        });
    });
});

describe('cloud admin', function () {
    it('shows and searches', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user) {
            cloudPlan($lab, ['stripe_invoice_paid' => true]);
            cloudPlan($lab, ['stripe_invoice_paid' => false], 'garage');
            $browser->login($user);
            $browser->visit('/admin');
            // PHP gives no order, so each search finds one user.
            foreach (['root', 'owner@coolify.test', 'strict', 'OWNER', '%', '', ['a'], 'nobody'] as $search) {
                if ($search !== '%') {
                    $browser->post('/admin/search', ['search' => $search], ACCOUNT_JSON);
                }
            }
        });
    })->with(['root', 'owner']);

    it('works as another user and comes back', function (string $as) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($as) {
            cloudPlan($lab, ['stripe_invoice_paid' => true]);
            $browser->random(['privateKeyName', 'remoteServerName'], false);
            $browser->login('root');
            $browser->visit('/admin');
            $browser->post('/admin/switch-user', ['userId' => $lab->ids['users'][$as]], ACCOUNT_JSON);
            $browser->visit('/projects');
            $browser->visit('/admin');
            $browser->post('/admin/switch-user', ['userId' => $lab->ids['users']['member']], ACCOUNT_JSON);
            $browser->post('/admin/back', [], ACCOUNT_JSON);
            $browser->visit('/admin');
            $browser->post('/admin/back', [], ACCOUNT_JSON);
        });
    })->with(['owner', 'member', 'undecided', 'new']);

    it('refuses', function (string $user, string $path, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $path, $form) {
            cloudPlan($lab, ['stripe_invoice_paid' => true]);
            $browser->onlyRefusals()->login($user);
            $browser->post($path, $form, ACCOUNT_JSON);
        });
    })->with([
        'a switch of an owner' => ['owner', '/admin/switch-user', ['userId' => 0]], 'a return of an owner' => ['owner', '/admin/back', []],
        'no user' => ['root', '/admin/switch-user', []], 'a bad user' => ['root', '/admin/switch-user', ['userId' => 'x']],
    ]);
});

describe('cloud settings', function () {
    it('show', function (string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path) {
            $browser->login('root');
            $browser->visit($path);
        });
    })->with(['/settings', '/settings/advanced', '/settings/updates', '/upgrade']);

    it('save', function (string $path, array $form, ?string $page = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $form, $page) {
            $browser->login('root');
            inertiaForm($browser, $path, $form, $page);
        });
    })->with(fn () => [
        'general' => ['/settings', GENERAL_FORM], 'updates' => ['/settings/updates', UPDATES_FORM],
        'advanced' => ['/settings/advanced', [...ADVANCED_FORM, 'server_validation_rate_limit_seconds' => 120, 'server_validation_max_failures_per_ip' => 18, 'server_validation_max_failures_per_team' => 19]],
        'advanced at once' => ['/settings/advanced/instant-save', [...ADVANCED_FORM, 'server_validation_rate_limit_seconds' => 120], '/settings/advanced'],
        'a bad limit' => ['/settings/advanced', [...ADVANCED_FORM, 'server_validation_rate_limit_seconds' => -1]],
        'a bad key' => ['/settings/advanced', [...ADVANCED_FORM, 'domain_connect_private_key' => 'no key']],
    ]);

    it('keep the Domain Connect key', function (Closure $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form) {
            $browser->login('root');
            inertiaForm($browser, '/settings/advanced', [...ADVANCED_FORM, 'domain_connect_private_key' => $form(cloudKey())]);
            $browser->log[] = ['key' => decrypt(DB::table('instance_settings')->value('domain_connect_private_key'), false)];
            $browser->visit('/settings/advanced');
            inertiaForm($browser, '/settings/advanced', ADVANCED_FORM);
            inertiaForm($browser, '/settings/advanced/domain-connect-key/clear', ADVANCED_FORM, '/settings/advanced');
        });
    })->with(['with lines' => [fn (string $key): string => $key], 'in one line' => [fn (string $key): string => str_replace("\n", '\n', trim($key))], 'of Windows' => [fn (string $key): string => str_replace("\n", "\r\n", $key)]]);
});

describe('cloud domains', function () {
    it('open at Cloudflare', function (bool $key, string $user = 'owner', ?string $ip = null, array $app = [], array $candidates = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($key, $user, $ip, $app, $candidates) {
            cloudPlan($lab, ['stripe_invoice_paid' => true]);
            webDomainApp($app);
            webDomainService();
            if ($ip !== null) {
                DB::table('servers')->update(['ip' => $ip]);
            }
            if ($key) {
                DB::table('instance_settings')->update(['domain_connect_private_key' => encrypt(cloudKey(), false)]);
            }
            $browser->login($user);
            foreach ([WEB_DOMAINS, WEB_SERVICE.'/domains'] as $page) {
                $browser->visit($page);
                $browser->post("$page/cloudflare/open", ['candidates' => $candidates], WEB_JSON);
                $browser->post("$page/cloudflare/apply", ['candidates' => $candidates], WEB_JSON);
            }
        });
    })->with([
        'with a key' => [true], 'without a key' => [false], 'as member' => [true, 'member'], 'as granted' => [true, 'granted'],
        'private address' => [true, 'owner', '10.0.0.4'], 'IPv6' => [true, 'owner', '2606:4700::1111'], 'host name' => [true, 'owner', 'node.example.com'],
        'without a domain' => [true, 'owner', null, ['fqdn' => null]],
        'other domains' => [true, 'owner', null, [], ['https://Shop.Example.co.uk:80/x', null]],
        'more domains' => [true, 'owner', null, [], ['https://a.b.example.com.au', 'https://user.github.io']], 'a host without a domain' => [true, 'owner', null, [], ['https://localhost']], 'too many domains' => [true, 'owner', null, [], ['a', 'b', 'c']],
    ]);
});

describe('cloud pages', function () {
    it('show', function (string $path, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($path, $user) {
            $browser->random(['state', 'installation', 'oauthState', ...$path === '/sources' ? ['name'] : []], false);
            cloudPlan($lab, ['stripe_invoice_paid' => true]);
            foreach (['gitlab', 'gitea'] as $kind) {
                sourceApp($lab, $kind);
            }
            sourceApp($lab, 'github', sourceRegistered($lab));
            $browser->login($user);
            $browser->visit($path);
        });
    })->with([
        ['/sources'], ['/source/github/github-one'], ['/source/gitea/gitea-one'], ['/notifications/email'], ['/profile'], ['/servers'], ['/shell/search'],
        ['/shell/search', 'member'], ['/shell/search', 'root'], ['/source/github/github-one', 'member'],
    ]);

    it('goes from the explanation to a remote server', function (string $action, array $form = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($action, $form) {
            cloudPlan($lab, ['stripe_invoice_paid' => true]);
            boardingShop($browser);
            $browser->visit('/onboarding');
            boarding($browser, $action, [], $form);
        });
    })->with(['explanation' => ['explanation'], 'server type' => ['server-type', ['type' => 'remote']]]);

    it('says what the deletion of an account removes', function (array $plan) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($plan) {
            cloudPlan($lab, $plan);
            DB::table('team_user')->where('user_id', '!=', $lab->ids['users']['owner'])->delete();
            $browser->login();
            $browser->visit('/profile');
        });
    })->with(['paid' => [['stripe_invoice_paid' => true]], 'cancelled and unpaid' => [['stripe_cancel_at_period_end' => true]]]);

    it('changes the email address without mail settings', function (?array $plan) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($plan) {
            $browser->random(['email_change_code', 'verificationCode', 'expiresAt']);
            cloudPlan($lab, $plan);
            $browser->login();
            $browser->send('POST', '/profile/email', ['new_email' => 'New@Example.com'], [...profileToken($browser), ...PROFILE_PAGE]);
            $code = DB::table('users')->where('id', $lab->ids['users']['owner'])->value('email_change_code');
            $browser->send('POST', '/profile/email/verify', ['email_verification_code' => $code], [...profileToken($browser), ...PROFILE_PAGE]);
        });
    })->with(['paid' => [['stripe_invoice_paid' => true]], 'cancelled and unpaid' => [['stripe_cancel_at_period_end' => true]]]);

    it('leaves the billing to PHP', function (string $method, string $path) {
        inGo(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($method, $path) {
            cloudPlan($lab, ['stripe_invoice_paid' => true]);
            $browser->onlyRefusals()->login();
            $reply = $browser->send($method, $path, ['password' => LARAVEL_GO_WEB_PASSWORD], [...profileToken($browser), ...ACCOUNT_JSON]);
            expect($reply->status)->toBe(501)->and($reply->header('X-Coolify-Runtime'))->toBe('unported')
                ->and(DB::table('users')->where('id', $lab->ids['users']['owner'])->exists())->toBeTrue();
        });
    })->with([['DELETE', '/profile'], ['GET', '/subscription']]);
});
