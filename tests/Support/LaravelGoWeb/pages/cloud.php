<?php

use Illuminate\Support\Facades\DB;

// Coolify Cloud: LARAVEL_GO_WEB_CLOUD=1 scripts/test-laravel-go-web.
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
});

/** A reply of Stripe. */
function stripeReply(string $call, array $body, int $status = 200, array $more = []): array
{
    return ['match' => strtok($call, ' ').' https://api.stripe.com/v1/'.strtok(''), 'status' => $status, 'body' => $body, ...$more];
}

function stripeList(string $call, array ...$items): array
{
    return stripeReply($call, ['object' => 'list', 'url' => '/v1/'.explode('?', explode(' ', $call)[1])[0], 'has_more' => false, 'data' => $items]);
}

function stripePlan(array $more = []): array
{
    return [
        'id' => 'sub_bakery', 'object' => 'subscription', 'customer' => 'cus_bakery', 'status' => 'active', 'cancel_at_period_end' => false, 'start_date' => time() - 5 * 86400, 'current_period_end' => 1790000000,
        'items' => ['object' => 'list', 'data' => [['id' => 'si_1', 'object' => 'subscription_item', 'quantity' => 3, 'price' => ['id' => 'price_yearly', 'object' => 'price', 'currency' => 'eur', 'lookup_key' => 'dynamic_yearly', 'recurring' => ['interval' => 'year']]]]], ...$more,
    ];
}

function stripeError(string $call, string $message = 'Stripe says no', int $status = 400): array
{
    return stripeReply($call, ['error' => ['message' => $message, 'type' => 'invalid_request_error']], $status);
}

const CLOUD_PAID = ['stripe_invoice_paid' => true, 'stripe_plan_id' => 'price_yearly'];

describe('cloud subscription', function () {
    it('shows the plan', function (?array $plan, string $user = 'owner', array $http = [], ?Closure $change = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($plan, $user, $http, $change) {
            cloudPlan($lab, $plan);
            $change && $change($lab);
            $browser->login($user);
            $browser->outside(http: $http);
            foreach (['/subscription', '/subscription/new'] as $path) {
                $browser->visit($path);
            }
        });
    })->with([
        'yearly' => [CLOUD_PAID], 'monthly' => [['stripe_invoice_paid' => true, 'stripe_plan_id' => 'price_monthly', 'stripe_cancel_at_period_end' => true]], 'another plan' => [['stripe_invoice_paid' => true, 'stripe_plan_id' => 'price_other']],
        'without a plan' => [['stripe_invoice_paid' => true]], 'unpaid' => [['stripe_plan_id' => 'price_yearly', 'stripe_past_due' => true]], 'ending' => [['stripe_plan_id' => 'price_yearly', 'stripe_cancel_at_period_end' => true]],
        'none' => [null], 'none as member' => [null, 'member'], 'as member' => [CLOUD_PAID, 'member'], 'as root' => [null, 'root'],
        'too many servers' => [CLOUD_PAID, 'owner', [], fn (LaravelGoWebLab $lab) => DB::table('teams')->where('id', $lab->ids['teams']['bakery'])->update(['custom_server_limit' => 0])],
        'a user alone' => [CLOUD_PAID, 'owner', [
            stripeList('GET customers?email=owner', ['id' => 'cus_other', 'object' => 'customer']),
            stripeList('GET subscriptions?customer=cus_bakery', stripePlan(), stripePlan(['id' => 'sub_second', 'metadata' => ['team_id' => '404']])),
            stripeList('GET subscriptions?customer=cus_other', stripePlan(['id' => 'sub_lost']), stripePlan(['id' => 'sub_over', 'status' => 'incomplete_expired'])),
        ], fn (LaravelGoWebLab $lab) => DB::table('team_user')->where('user_id', '!=', $lab->ids['users']['owner'])->delete()],
    ]);

    it('is read again from Stripe', function (array $http, ?array $plan = ['stripe_past_due' => true]) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($http, $plan) {
            cloudPlan($lab, $plan);
            $browser->login();
            $browser->outside(http: array_map(fn (array $rule): array => json_decode(str_replace('"<team>"', '"'.$lab->ids['teams']['bakery'].'"', json_encode($rule)), true), $http));
            $browser->post('/subscription/status', [], ACCOUNT_JSON);
            $browser->visit('/subscription/new');
        });
    })->with(function () {
        $customer = stripeReply('GET customers/cus_bakery', ['id' => 'cus_bakery', 'object' => 'customer']);
        $has = fn (array $more = []): array => stripeList('GET subscriptions?customer=cus_bakery', stripePlan(['id' => 'sub_other', 'metadata' => ['team_id' => '99999']]), stripePlan(['id' => 'sub_new', 'metadata' => ['team_id' => '<team>'], ...$more]));

        return [
            'active' => [[$customer, $has()]], 'unpaid' => [[$customer, $has(['status' => 'unpaid'])]], 'past due' => [[$customer, $has(['status' => 'past_due'])]],
            'more servers than allowed' => [[$customer, $has(['items' => ['object' => 'list', 'data' => [['id' => 'si', 'quantity' => 500, 'price' => ['id' => 'price_monthly', 'lookup_key' => 'dynamic']]]]])]],
            'another price' => [[$customer, $has(['cancel_at_period_end' => true, 'items' => ['object' => 'list', 'data' => [['id' => 'si', 'quantity' => 9, 'price' => ['id' => 'price_old', 'lookup_key' => 'basic']]]]])]],
            'of another team' => [[$customer, stripeList('GET subscriptions?customer=cus_bakery', stripePlan(['metadata' => ['team_id' => '99999']]))]],
            'cancelled' => [[$customer, stripeList('GET subscriptions?customer=cus_bakery')]], 'failing' => [[stripeError('GET customers/cus_bakery')]], 'never bought' => [[], null],
        ];
    });

    it('starts a checkout', function (array $http, ?array $plan, string $type = 'dynamic-monthly') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($http, $plan, $type) {
            cloudPlan($lab, $plan);
            $browser->login();
            $browser->outside(http: $http);
            $browser->post('/subscription/checkout', ['type' => $type], ACCOUNT_JSON);
        });
    })->with(function () {
        $none = stripeList('GET subscriptions?customer=cus_bakery');
        $empty = stripeList('GET checkout/sessions?customer=cus_bakery');
        $made = stripeReply('POST checkout/sessions', ['id' => 'cs_new', 'object' => 'checkout.session', 'url' => 'https://checkout.stripe.com/c/new']);
        $open = stripeList('GET checkout/sessions?customer=cus_bakery', ['id' => 'cs_pay', 'object' => 'checkout.session', 'mode' => 'payment', 'status' => 'open'], ['id' => 'cs_open', 'object' => 'checkout.session', 'mode' => 'subscription', 'status' => 'open', 'url' => 'https://checkout.stripe.com/c/open']);
        $items = fn (string ...$prices): array => stripeList('GET checkout/sessions/cs_open/line_items', ...array_map(fn (string $price): array => ['id' => "li_$price", 'object' => 'item', 'price' => ['id' => $price, 'object' => 'price']], $prices));
        $expire = stripeReply('POST checkout/sessions/cs_open/expire', ['id' => 'cs_open', 'object' => 'checkout.session', 'status' => 'expired']);
        $portal = stripeReply('POST billing_portal/sessions', ['id' => 'bps', 'object' => 'billing_portal.session', 'url' => 'https://billing.stripe.com/p/1?a=b&c="d"']);
        $blocked = fn (string $status): array => stripeReply('GET subscriptions?customer=cus_bakery', ['object' => 'list', 'url' => '/v1/subscriptions', 'has_more' => true, 'data' => [stripePlan(['id' => 'sub_old', 'status' => 'canceled'])]], more: ['sequence' => [
            ['status' => 200, 'body' => ['object' => 'list', 'url' => '/v1/subscriptions', 'has_more' => true, 'data' => [stripePlan(['id' => 'sub_old', 'status' => 'canceled'])]]],
            ['status' => 200, 'body' => ['object' => 'list', 'url' => '/v1/subscriptions', 'has_more' => false, 'data' => [stripePlan(['id' => 'sub_late', 'status' => $status])]]],
        ]]);
        $old = ['stripe_past_due' => false];

        return [
            'of a new customer' => [[stripeReply('POST customers', ['id' => 'cus_bakery', 'object' => 'customer']), $none, $empty, $made], null],
            'yearly' => [[$none, $empty, $made], $old, 'dynamic-yearly'], 'of an unknown type' => [[$none, $empty, $made], $old, 'gift'],
            'that is open' => [[$none, $open, $items('price_monthly')], $old], 'instead of another one' => [[$none, $open, $items('price_yearly'), $expire, $made], $old], 'instead of two prices' => [[$none, $open, $items('price_monthly', 'price_yearly'), $expire, $made], $old],
            'with a plan' => [[], ['stripe_invoice_paid' => true]], 'that Stripe refuses' => [[$none, stripeError('GET checkout/sessions?customer=cus_bakery')], $old], 'without a customer' => [[stripeError('POST customers')], null],
            ...array_combine(array_map(fn (string $status): string => "of a customer who is $status", $states = ['active', 'trialing', 'incomplete', 'past_due', 'unpaid', 'paused']), array_map(fn (string $status): array => [[$blocked($status), ...in_array($status, ['active', 'trialing'], true) ? [] : [$portal]], $old], $states)),
            'without a billing portal' => [[$blocked('unpaid'), stripeError('POST billing_portal/sessions')], $old],
        ];
    });

    it('opens the billing portal', function (?array $plan, array $http, array $form = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($plan, $http, $form) {
            cloudPlan($lab, $plan);
            $browser->login();
            $browser->outside(http: $http);
            $browser->post('/subscription/portal', $form === ['teamId' => 'own'] ? ['teamId' => $lab->ids['teams']['bakery']] : $form, ACCOUNT_JSON);
        });
    })->with([
        'of the team' => [CLOUD_PAID, [stripeReply('POST billing_portal/sessions', ['id' => 'bps', 'object' => 'billing_portal.session', 'url' => 'https://billing.stripe.com/p/1'])]],
        'of the page' => [CLOUD_PAID, [stripeReply('POST billing_portal/sessions', ['id' => 'bps', 'object' => 'billing_portal.session', 'url' => 'https://billing.stripe.com/p/1'])], ['teamId' => 'own']],
        'never without a customer' => [null, []],
    ]);

    it('gives the refund and the price', function (?array $plan, array $http, array $forms = [['quantity' => '5']]) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($plan, $http, $forms) {
            cloudPlan($lab, $plan);
            $browser->login();
            $browser->outside(http: $http);
            $team = ['teamId' => $lab->ids['teams']['bakery']];
            $browser->post('/subscription/refund-eligibility', $team, ACCOUNT_JSON);
            foreach ($forms as $form) {
                $browser->post('/subscription/price-preview', $form + $team, ACCOUNT_JSON);
            }
        });
    })->with(function () {
        $plan = fn (array $more = []): array => stripeReply('GET subscriptions/sub_bakery', stripePlan($more));
        $invoice = fn (array $taxes = [], array $more = []): array => stripeReply('GET invoices/upcoming', ['object' => 'invoice', 'amount_due' => 4321, 'subtotal' => 3000, 'lines' => ['object' => 'list', 'data' => [
            ['amount' => 777, 'proration' => true, 'tax_amounts' => [['amount' => 210, 'inclusive' => false]]], ['amount' => 3001, 'proration' => false, 'tax_amounts' => $taxes]]], ...$more]);
        // Stripe expands the rate in the invoice, because it cannot be read later.
        $rate = ['total_tax_amounts' => [['tax_rate' => ['id' => 'txr_1', 'object' => 'tax_rate', 'percentage' => 27.5, 'display_name' => 'VAT', 'jurisdiction' => 'HU']]]];
        $tax = fn (int $amount, bool $inclusive = false): array => ['amount' => $amount, 'inclusive' => $inclusive];

        return [
            'of a new plan' => [CLOUD_PAID, [$plan(), $invoice([$tax(825)], $rate)], [['quantity' => '5'], ['quantity' => '0'], [], ['quantity' => 'x'], ['quantity' => '2.5']]],
            'with two taxes' => [CLOUD_PAID, [$plan(), $invoice([$tax(300), $tax(99), $tax(50, true)], $rate)]], 'with reverse charge' => [CLOUD_PAID, [$plan(), $invoice([$tax(0)], $rate)]],
            'without a tax rate' => [CLOUD_PAID, [$plan(['start_date' => time() - 40 * 86400]), $invoice([$tax(633)])]], 'without tax' => [CLOUD_PAID, [$plan(['status' => 'past_due']), $invoice(more: ['amount_due' => null, 'total' => 12])]],
            'without items' => [CLOUD_PAID, [$plan(['items' => ['object' => 'list', 'data' => []], 'start_date' => time() - 29 * 86400 - 60])]],
            'after a refund' => [CLOUD_PAID + ['stripe_refunded_at' => '2026-01-01'], [stripeError('GET subscriptions/sub_bakery')]], 'of a missing plan' => [CLOUD_PAID, [stripeError('GET subscriptions/sub_bakery', status: 404)]], 'without Stripe' => [CLOUD_PAID, [stripeError('GET subscriptions/sub_bakery', status: 402)]],
            'of an unpaid plan' => [['stripe_past_due' => true], []], 'without a plan' => [CLOUD_PAID + ['stripe_subscription_id' => null], []],
        ];
    });

    it('changes the server limit', function (string $quantity, array $http, ?array $plan = CLOUD_PAID) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($quantity, $http, $plan) {
            cloudPlan($lab, $plan);
            DB::table('teams')->where('id', $lab->ids['teams']['bakery'])->update(['custom_server_limit' => 4]);
            $browser->login();
            $browser->outside(http: $http);
            $browser->post('/subscription/quantity', ['quantity' => $quantity, 'teamId' => $lab->ids['teams']['bakery']], ACCOUNT_JSON);
        });
    })->with(function () {
        $plan = stripeReply('GET subscriptions/sub_bakery', stripePlan());
        $changed = fn (string $status, array ...$more): array => stripeReply('POST subscriptions/sub_bakery', [], more: ['sequence' => [['status' => 200, 'body' => stripePlan(['latest_invoice' => ['id' => 'in_1', 'object' => 'invoice', 'status' => $status]])], ...$more]]);
        $void = stripeReply('POST invoices/in_1/void', ['id' => 'in_1', 'object' => 'invoice']);

        return [
            'to more' => ['7', [$plan, $changed('paid')]], 'to the same' => ['4', []], 'below the minimum' => ['1', []], 'without a payment' => ['7', [$plan, $changed('open'), $void]],
            'without a payment and a way back' => ['7', [$plan, $changed('open', ['status' => 402, 'body' => ['error' => ['message' => 'no']]]), $void]], 'that Stripe refuses' => ['7', [$plan, stripeError('POST subscriptions/sub_bakery', "No such item: 'si_1'")]],
            'while Stripe is down' => ['7', [stripeError('GET subscriptions/sub_bakery', status: 402)]], 'without an item' => ['7', [stripeReply('GET subscriptions/sub_bakery', stripePlan(['items' => ['object' => 'list', 'data' => []]]))]],
            'of an unpaid plan' => ['7', [], ['stripe_past_due' => true]], 'of no plan' => ['7', [], CLOUD_PAID + ['stripe_subscription_id' => null]],
        ];
    });

    it('ends', function (string $action, array $http, array $form = [], array $plan = CLOUD_PAID, ?Closure $change = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($action, $http, $form, $plan, $change) {
            cloudPlan($lab, $plan);
            $change && $change($lab);
            $browser->login();
            $browser->outside(http: $http);
            $browser->post("/subscription/$action", $form + ['password' => LARAVEL_GO_WEB_PASSWORD, 'teamId' => $lab->ids['teams']['bakery']], ACCOUNT_JSON);
            $browser->visit('/projects');
        });
    })->with(function () {
        $plan = stripeReply('GET subscriptions/sub_bakery', stripePlan());
        $end = stripeReply('DELETE subscriptions/sub_bakery', stripePlan(['status' => 'canceled']));
        $update = stripeReply('POST subscriptions/sub_bakery', stripePlan());
        $invoice = stripeList('GET invoices?', ['id' => 'in_1', 'object' => 'invoice', 'payment_intent' => 'pi_1']);
        $refund = stripeReply('POST refunds', ['id' => 're_1', 'object' => 'refund']);
        $alone = fn (LaravelGoWebLab $lab) => DB::table('team_user')->where('user_id', '!=', $lab->ids['users']['owner'])->delete();
        $lists = [stripeList('GET customers?email=owner'), stripeList('GET subscriptions?customer=cus_bakery')];
        $delete = ['selectedActions' => ['deleteAccount']];

        return [
            'at the end of the period' => ['cancel-at-period-end', [$update]], 'at the end of the period only once' => ['cancel-at-period-end', [], [], CLOUD_PAID + ['stripe_cancel_at_period_end' => true]], 'at the end of the period without Stripe' => ['cancel-at-period-end', [stripeError('POST subscriptions/sub_bakery')]],
            'not' => ['resume', [$update], [], CLOUD_PAID + ['stripe_cancel_at_period_end' => true]], 'not without a cancellation' => ['resume', []],
            'now' => ['cancel-now', [$end]], 'now without Stripe' => ['cancel-now', [stripeError('DELETE subscriptions/sub_bakery')]], 'now with a refund' => ['cancel-now', [$plan, $invoice, $refund, $end], ['selectedActions' => ['refundLatestPayment']]],
            'with a refund' => ['refund', [$plan, $invoice, $refund, $end]], 'without an invoice' => ['refund', [$plan, stripeList('GET invoices?')]], 'without a payment' => ['refund', [$plan, stripeList('GET invoices?', ['id' => 'in_1', 'object' => 'invoice', 'payment_intent' => null])]],
            'with a refused refund' => ['refund', [$plan, $invoice, stripeError('POST refunds')]], 'only with a refund' => ['refund', [$plan, $invoice, $refund, stripeError('DELETE subscriptions/sub_bakery')]], 'not after a refund' => ['refund', [], [], CLOUD_PAID + ['stripe_refunded_at' => '2026-01-01']],
            'not with a wrong password' => ['cancel-now', [], ['password' => 'wrong']], 'not for a team of others' => ['cancel-now', [], $delete, CLOUD_PAID, fn (LaravelGoWebLab $lab) => DB::table('team_user')->where('user_id', '!=', $lab->ids['users']['owner'])->update(['role' => 'member'])],
            'with the account' => ['cancel-now', [$end, ...$lists], $delete, CLOUD_PAID, $alone], 'but keeps the account' => ['cancel-now', [$end, stripeError('GET customers?email=owner', status: 402)], $delete, CLOUD_PAID, $alone],
        ];
    });

    it('refuses', function (string $user, string $path, array $form = [], array $plan = CLOUD_PAID) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $path, $form, $plan) {
            cloudPlan($lab, $plan);
            $browser->onlyRefusals()->login($user);
            $browser->post("/subscription/$path", $form, ACCOUNT_JSON);
        });
    })->with(fn () => [
        ...array_map(fn (string $path): array => ['member', $path, ['password' => LARAVEL_GO_WEB_PASSWORD]], ['status', 'checkout', 'portal', 'delete-team']),
        ...array_map(fn (string $path): array => ['owner', $path, ['password' => LARAVEL_GO_WEB_PASSWORD, 'teamId' => '0', 'quantity' => 5]], ['portal', 'refund-eligibility', 'price-preview', 'quantity', 'refund', 'cancel-now', 'cancel-at-period-end', 'resume']),
        ['owner', 'refund', ['password' => LARAVEL_GO_WEB_PASSWORD]], ['owner', 'delete-team', ['password' => 'wrong']], ['owner', 'delete-team', ['password' => LARAVEL_GO_WEB_PASSWORD]],
    ]);

    it('lets the owner delete the team', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) {
            $browser->login('new');
            $browser->post('/subscription/delete-team', ['password' => LARAVEL_GO_WEB_PASSWORD], ACCOUNT_JSON);
        });
    });

    it('ends with the account', function (array $http, string $password = LARAVEL_GO_WEB_PASSWORD) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($http, $password) {
            cloudPlan($lab, ['stripe_cancel_at_period_end' => true]);
            DB::table('team_user')->where('user_id', '!=', $lab->ids['users']['owner'])->delete();
            $browser->login();
            $browser->outside(http: $http);
            $browser->send('DELETE', '/profile', ['password' => $password], [...profileToken($browser), ...ACCOUNT_JSON]);
        });
    })->with(function () {
        $lists = [stripeList('GET customers?email=owner', ['id' => 'cus_other', 'object' => 'customer']), stripeList('GET subscriptions?customer=cus_bakery', stripePlan()), stripeList('GET subscriptions?customer=cus_other', stripePlan(['id' => 'sub_lost']))];
        $plan = stripeReply('GET subscriptions/sub_bakery', stripePlan());

        return [
            'of the team and the email' => [[...$lists, $plan, stripeReply('DELETE subscriptions/sub_bakery', stripePlan()), stripeReply('GET subscriptions/sub_lost', ['error' => ['message' => 'No such subscription', 'code' => 'resource_missing']], 404)]],
            'but not when Stripe refuses' => [[...$lists, $plan, stripeError('DELETE subscriptions/sub_bakery')]], 'but not when Stripe is down' => [[stripeError('GET customers?email=owner', status: 402)]],
        ];
    });
});
