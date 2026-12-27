<?php

use App\Jobs\StripeProcessJob;
use App\Jobs\SubscriptionCheckoutReminderJob;
use App\Jobs\SubscriptionInvoiceFailedJob;
use App\Jobs\UpdateStripeCustomerEmailJob;
use App\Jobs\VerifyStripeSubscriptionStatusJob;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Subscription;
use App\Models\Team;
use App\Models\User;
use Illuminate\Cache\RateLimiter;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Facade;
use Stripe\ApiRequestor;
use Stripe\HttpClient\CurlClient;
use Stripe\Stripe;
use Stripe\StripeClient;

/*
 * Team 1 pays with cus_1 and sub_1 and has two servers. Team 2 has the owner of team 1 and no subscription. Team 3 has
 * another owner, and pays with cus_3 and sub_3. Team 4 has a row of cus_4 without a Stripe subscription.
 */
$model = fn (string $class, int $id): array => ['model' => $class, 'id' => $id];

/** Coolify Cloud, with the Stripe SDK connected to the fixture server. */
$cloud = function (): void {
    config(['constants.coolify.self_hosted' => false, 'subscription.stripe_api_key' => 'sk_test', 'subscription.stripe_excluded_plans' => 'plan_other,plan_old']);
    putenv('RESEND_BASE_URL=http://api.resend.com');
    Stripe::$apiBase = 'http://api.stripe.com';
    ApiRequestor::setHttpClient(new CurlClient([CURLOPT_PROXY => getenv('HTTP_PROXY')]));
    // The limiter keeps the cache store of the run before.
    app()->forgetInstance(RateLimiter::class);
    Facade::clearResolvedInstance(RateLimiter::class);
    app()->bind(StripeClient::class, fn () => new StripeClient(['api_key' => 'sk_test', 'api_base' => 'http://api.stripe.com']));
};
$env = ['COOLIFY_CLOUD' => 'true', 'STRIPE_API_KEY' => 'sk_test', 'STRIPE_EXCLUDED_PLANS' => 'plan_other,plan_old', 'RESEND_BASE_URL' => 'http://api.resend.com'];
$normalize = function (array $result): array {
    foreach ($result['outside']['http'] as &$call) {
        $call['url'] = str_replace('http://api.stripe.com', 'https://api.stripe.com', $call['url']);
        $call['headers'] = array_intersect_key($call['headers'], array_flip(['authorization', 'stripe-version']));
    }

    return $result;
};
$case = function (string $job, array $args, array $case = []) use ($cloud, $env, $normalize): array {
    $before = $case['before'] ?? null;
    $case['before'] = function () use ($cloud, $before): void {
        $cloud();
        $before && $before();
    };

    return $case + ['job' => $job, 'args' => $args, 'env' => $env, 'normalize' => $normalize, 'outcome' => 'done'];
};
$event = fn (string $type, array $data, array $more = []): array => $case(StripeProcessJob::class, ['event' => ['id' => 'evt_1', 'object' => 'event', 'type' => $type, 'data' => ['object' => $data]]], $more);

$subscription = fn (int $id, array $values): Closure => fn () => DB::table('subscriptions')->where('id', $id)->update($values);
$calls = fn (array $result): string => implode("\n", array_map(fn (array $call): string => "{$call['method']} {$call['url']} ".(is_string($call['body']) ? $call['body'] : json_encode($call['body'], JSON_UNESCAPED_SLASHES)), $result['outside']['http']));
$saves = fn (array $values, int $id = 1): Closure => fn (array $result) => expect($result['rows']['subscriptions']['changed'][$id])->toHaveKeys(array_keys($values));
$queues = fn (string ...$texts): Closure => fn (array $result) => expect(json_encode($result['queued'], JSON_UNESCAPED_SLASHES))->toContain(...$texts);
$nothing = fn (array $result) => expect($result['rows'])->toBe([])->and($result['queued'])->toBe([]);

$stripe = fn (string $path, array $body, int $status = 200): array => ['match' => "/v1/$path", 'status' => $status, 'body' => $body];
$status = fn (string $status, string $id = 'sub_1'): array => $stripe("subscriptions/$id", ['id' => $id, 'object' => 'subscription', 'status' => $status, 'cancel_at_period_end' => true]);
$list = fn (string $path, array $data, bool $more = false): array => $stripe($path, ['object' => 'list', 'url' => '/v1/'.strtok($path, '?'), 'has_more' => $more, 'data' => $data]);
$error = fn (string $path, string $code = 'api_error', int $code2 = 402): array => $stripe($path, ['error' => ['message' => 'Stripe says no', 'code' => $code]], $code2);

$checkout = fn (array $data = []): array => $data + ['id' => 'cs_1', 'mode' => 'subscription', 'client_reference_id' => '1:1', 'subscription' => 'sub_new', 'customer' => 'cus_new'];
$changed = fn (array $data = []): array => $data + [
    'id' => 'sub_1', 'customer' => 'cus_1', 'status' => 'active', 'cancel_at_period_end' => false, 'metadata' => ['team_id' => '1', 'user_id' => '1'],
    'items' => ['data' => [['subscription' => 'sub_1', 'quantity' => 5, 'plan' => ['id' => 'plan_1'], 'price' => ['lookup_key' => 'basic']]]],
];
$verify = fn (int $id, array $http, array $more = []): array => $case(VerifyStripeSubscriptionStatusJob::class, ['subscription' => $model('Subscription', $id)], ['http' => $http] + $more);
$invoice = fn (int $team, array $http, array $more = []): array => $case(SubscriptionInvoiceFailedJob::class, ['team' => $model('Team', $team)], ['http' => $http] + $more);
$portal = $stripe('billing_portal/sessions', ['id' => 'bps_1', 'object' => 'billing_portal.session', 'url' => 'https://billing.stripe.com/p/1?a=b&c=d']);
$resend = ['match' => 'api.resend.com', 'body' => ['id' => 'mail-1']];
$email = fn (array $args, array $http, array $more = []): array => $case(UpdateStripeCustomerEmailJob::class, $args + ['team' => $model('Team', 1), 'userId' => 1, 'newEmail' => 'new+1@example.com', 'oldEmail' => 'Owner@example.com'], ['http' => $http] + $more);
$customer = $stripe('customers/cus_1', ['id' => 'cus_1', 'object' => 'customer', 'email' => 'owner@example.com']);

$now = strtotime('2026-03-04 05:06:07 UTC');

$fraud = ['id' => 'issfr_1', 'charge' => 'ch_1', 'payment_intent' => 'pi_1'];
$intent = $stripe('payment_intents/pi_1', ['id' => 'pi_1', 'object' => 'payment_intent', 'customer' => 'cus_1', 'status' => 'requires_payment_method']);
$refund = $stripe('refunds', ['id' => 're_1', 'object' => 'refund']);
$owned = $stripe('customers/cus_1', ['id' => 'cus_1', 'object' => 'customer', 'email' => 'Owner@example.com']);
$open = fn (string $id, string $customer, array $metadata = [], string $status = 'active'): array => ['id' => $id, 'object' => 'subscription', 'customer' => $customer, 'status' => $status, 'metadata' => (object) $metadata];

// Subscription 4 has no customer. An event without a customer must not find it.
$unknown = fn (string $type, array $data, Closure $check): array => $event($type, $data, ['runtimes' => ['go'], 'check' => $check,
    'before' => fn () => DB::table('subscriptions')->where('id', 4)->update(['stripe_customer_id' => null])]);

return [
    // These jobs must change nothing.
    'idle' => [
        'ignores other checkouts',
        'ignores another reference',
        'ignores a checkout without a reference',
        'reminds one time in 7 days',
        'does not remind a paying team',
        'does not remind a member',
        'does not remind a stranger',
        'ignores an excluded plan',
        'ignores an unknown customer',
        'does not warn a paying team',
        'ignores a failed payment',
        'keeps the paid subscription',
        'keeps the paid subscription when an older one ends',
        'keeps the recorded subscription',
        'ignores a change of an excluded plan',
        'ignores the end of an unknown subscription',
        'ignores a paid invoice without a customer',
        'ignores a failed invoice without a customer',
        'changes no email for an admin',
        'changes no email without a subscription',
        'changes no email on a self-hosted instance',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com', 'resend_enabled' => true, 'resend_api_key' => 're_instance', 'resend_from_address' => 'coolify@example.com', 'resend_from_name' => 'Coolify']);
        foreach ([0, 1, 2, 3, 4] as $id) {
            Team::factory()->create(['id' => $id, 'name' => "team $id", 'custom_server_limit' => 2]);
        }
        foreach ([1 => 'owner@example.com', 2 => 'admin@example.com', 3 => 'member@example.com', 4 => 'other@example.com'] as $id => $address) {
            User::withoutEvents(fn () => User::factory()->create(['id' => $id, 'email' => $address, 'name' => "user $id"]));
        }
        foreach ([[1, 1, 'owner'], [1, 2, 'admin'], [1, 3, 'member'], [2, 1, 'owner'], [3, 4, 'owner'], [4, 4, 'owner']] as [$team, $user, $role]) {
            DB::table('team_user')->insert(['team_id' => $team, 'user_id' => $user, 'role' => $role]);
        }
        Team::find(0)->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root']);
        Team::find(1)->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/team', 'server_unreachable_webhook_notifications' => true]);
        foreach ([[1, 1, 'cus_1', 'sub_1', true], [3, 3, 'cus_3', 'sub_3', true], [4, 4, 'cus_4', null, false]] as [$id, $team, $customer, $stripeId, $paid]) {
            Subscription::factory()->create(['id' => $id, 'team_id' => $team, 'stripe_customer_id' => $customer, 'stripe_subscription_id' => $stripeId, 'stripe_invoice_paid' => $paid]);
        }
        foreach ([1, 2] as $id) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server $id", 'team_id' => 1, 'ip' => "192.0.2.1$id"]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        DB::statement("SELECT setval(pg_get_serial_sequence('subscriptions', 'id'), 100)");
    },

    'cases' => [
        // Checkout
        'links a checkout' => $event('checkout.session.completed', $checkout(['client_reference_id' => '1:1']), ['check' => $saves(['stripe_subscription_id' => 1, 'stripe_customer_id' => 1])]),
        'creates the subscription of a checkout' => $event('checkout.session.completed', $checkout(['client_reference_id' => '1:2']), ['check' => fn (array $result) => expect($result['rows'])->toHaveKey('subscriptions')]),
        'refuses a checkout of a member' => $event('checkout.session.completed', $checkout(['client_reference_id' => '3:1']), ['check' => $queues('is not an admin or owner of team 1')]),
        'refuses a checkout of a missing team' => $event('checkout.session.completed', $checkout(['client_reference_id' => '1:404']), ['check' => $queues('on null')]),
        'repeats a checkout of a stranger' => $event('checkout.session.completed', $checkout(['client_reference_id' => '4:1']), ['outcome' => 'retried']),
        'ignores other checkouts' => $event('checkout.session.completed', $checkout(['mode' => 'payment']), ['check' => $nothing]),
        'ignores another reference' => $event('checkout.session.completed', $checkout(['client_reference_id' => 'order-1']), ['check' => $nothing]),
        'ignores a checkout without a reference' => $event('checkout.session.completed', $checkout(['client_reference_id' => null]), ['check' => $nothing]),
        'reminds of an expired checkout' => $event('checkout.session.expired', $checkout(['client_reference_id' => '4:4', 'after_expiration' => ['recovery' => ['url' => 'https://checkout.stripe.com/r/1']]]), ['check' => $queues('SubscriptionCheckoutReminderJob', 'checkout.stripe.com')]),
        'reminds with the subscription page' => $event('checkout.session.expired', $checkout(['client_reference_id' => '4:4']), ['check' => $queues('/subscription/new')]),
        'reminds one time in 7 days' => $event('checkout.session.expired', $checkout(['client_reference_id' => '4:4']), ['before' => $subscription(4, ['stripe_checkout_reminder_sent_at' => '2026-02-25 05:06:07']), 'check' => $nothing]),
        'reminds again after 7 days' => $event('checkout.session.expired', $checkout(['client_reference_id' => '4:4']), ['before' => $subscription(4, ['stripe_checkout_reminder_sent_at' => '2026-02-25 05:06:06']), 'check' => $queues('SubscriptionCheckoutReminderJob')]),
        'does not remind a paying team' => $event('checkout.session.expired', $checkout(['client_reference_id' => '1:1']), ['check' => $nothing]),
        'does not remind a member' => $event('checkout.session.expired', $checkout(['client_reference_id' => '3:1']), ['check' => $nothing]),
        'does not remind a stranger' => $event('checkout.session.expired', $checkout(['client_reference_id' => '1:4']), ['check' => $nothing]),

        // Invoices
        ...collect(['active', 'past_due', 'canceled', 'incomplete_expired', 'unpaid', 'trialing'])->mapWithKeys(fn (string $name): array => [
            "checks a paid invoice of a subscription that is $name" => $event('invoice.paid', ['customer' => 'cus_1', 'amount_paid' => 500], ['http' => [$status($name)], 'before' => $subscription(1, ['stripe_invoice_paid' => false, 'ended_at' => '2026-02-01 00:00:00'])]),
        ])->all(),
        'checks a paid invoice later when Stripe fails' => $event('invoice.paid', ['customer' => 'cus_1'], ['http' => [$error('subscriptions/sub_1')], 'check' => $queues('VerifyStripeSubscriptionStatusJob', 'Stripe says no')]),
        'reports a wrong answer of Stripe' => $event('invoice.paid', ['customer' => 'cus_1'], ['http' => [$stripe('subscriptions/sub_1', ['message' => 'x'], 500)], 'check' => $queues('Invalid response object from API')]),
        'checks a paid invoice of an unknown subscription' => $event('invoice.paid', ['customer' => 'cus_4'], ['check' => $queues('VerifyStripeSubscriptionStatusJob')]),
        'ignores an excluded plan' => $event('invoice.paid', ['customer' => 'cus_1', 'lines' => ['data' => [['plan' => ['id' => 'plan_old']]]]], ['check' => $nothing]),
        'ignores an unknown customer' => $event('invoice.paid', ['customer' => 'cus_404'], ['check' => $nothing]),
        'warns about a failed invoice' => $event('invoice.payment_failed', ['id' => 'in_1', 'customer' => 'cus_4'], ['check' => $queues('SubscriptionInvoiceFailedJob')]),
        'does not warn a paying team' => $event('invoice.payment_failed', ['id' => 'in_1', 'customer' => 'cus_1'], ['check' => $nothing]),
        'does not warn while the payment runs' => $event('invoice.payment_failed', ['customer' => 'cus_4', 'payment_intent' => 'pi_1'], ['http' => [$stripe('payment_intents/pi_1', ['id' => 'pi_1', 'object' => 'payment_intent', 'status' => 'processing'])], 'check' => $nothing]),
        'warns a new customer later' => $event('invoice.payment_failed', ['customer' => 'cus_4', 'payment_intent' => 'pi_1'], ['http' => [$intent], 'before' => $subscription(4, ['created_at' => '2026-03-04 05:01:08']), 'check' => $queues('SubscriptionInvoiceFailedJob')]),
        'warns an older customer at once' => $event('invoice.payment_failed', ['customer' => 'cus_4', 'payment_intent' => 'pi_1'], ['http' => [$intent], 'before' => $subscription(4, ['created_at' => '2026-03-04 05:01:07']), 'check' => $queues('SubscriptionInvoiceFailedJob')]),
        'warns when Stripe fails' => $event('invoice.payment_failed', ['customer' => 'cus_4', 'payment_intent' => 'pi_1'], ['http' => [$error('payment_intents')], 'check' => $queues('SubscriptionInvoiceFailedJob')]),
        'ignores a failed payment' => $event('payment_intent.payment_failed', ['customer' => 'cus_4'], ['check' => $nothing]),
        'reports an unknown event' => $event('charge.updated', ['id' => 'ch_1'], ['check' => $queues('Unhandled event type: charge.updated')]),

        // Subscriptions
        'creates a subscription' => $event('customer.subscription.created', ['id' => 'sub_2', 'customer' => 'cus_2', 'metadata' => ['team_id' => '2', 'user_id' => '1']], ['check' => fn (array $result) => expect($result['rows']['subscriptions']['added'] ?? $result['rows']['subscriptions'])->not->toBeEmpty()]),
        'completes a subscription' => $event('customer.subscription.created', ['id' => 'sub_4', 'customer' => 'cus_4', 'metadata' => ['team_id' => '4', 'user_id' => '4']], ['check' => $saves(['stripe_subscription_id' => 1], 4)]),
        'refuses another customer of a team' => $event('customer.subscription.created', ['id' => 'sub_4', 'customer' => 'cus_9', 'metadata' => ['team_id' => '4', 'user_id' => '4']], ['check' => $queues('Stripe customer ID mismatch for team 4')]),
        'refuses a subscription of a member' => $event('customer.subscription.created', ['id' => 'sub_9', 'customer' => 'cus_9', 'metadata' => ['team_id' => '1', 'user_id' => '3']], ['check' => $queues('is not an admin')]),
        'refuses a subscription without a team' => $event('customer.subscription.created', ['id' => 'sub_9', 'customer' => 'cus_9', 'metadata' => []], ['check' => $queues('No team id or user id found')]),
        'refuses a second subscription without a team' => $event('customer.subscription.created', ['id' => 'sub_9', 'customer' => 'cus_1'], ['check' => $queues('Subscription already exists')]),
        ...collect(['active', 'past_due', 'paused', 'incomplete_expired', 'unpaid', 'trialing'])->mapWithKeys(fn (string $name): array => [
            "follows a subscription that is $name" => $event('customer.subscription.updated', $changed(['status' => $name, 'cancellation_details' => ['feedback' => 'too_expensive', 'comment' => 'Bye']]), ['check' => $saves(['stripe_plan_id' => 1])]),
            "follows an ended subscription that is $name" => $event('customer.subscription.updated', $changed(['status' => $name]), ['before' => $subscription(1, ['stripe_invoice_paid' => false, 'stripe_subscription_id' => null, 'ended_at' => '2026-02-01 00:00:00'])]),
        ])->all(),
        'stops the servers of an unpaid subscription' => $event('customer.subscription.updated', $changed(['status' => 'unpaid']), ['before' => fn () => DB::table('servers')->update(['unreachable_count' => 2]), 'check' => fn (array $result) => expect($result['rows'])->toHaveKeys(['servers', 'server_settings', 'notification_throttles'])->and(json_encode($result['queued']))->toContain('Unreachable')]),
        'changes the server limit' => $event('customer.subscription.updated', $changed(['items' => ['data' => [['quantity' => 500, 'price' => ['lookup_key' => 'dynamic_monthly']]]], 'plan' => ['id' => 'plan_2']]), ['check' => $queues('ServerLimitCheckJob')]),
        'uses the smallest server limit' => $event('customer.subscription.updated', $changed(['items' => ['data' => [['quantity' => 1, 'price' => ['lookup_key' => 'dynamic_monthly']]]]]), ['before' => fn () => DB::table('teams')->update(['custom_server_limit' => 9]), 'check' => $queues('ServerLimitCheckJob')]),
        'keeps the paid subscription' => $event('customer.subscription.updated', $changed(['id' => 'sub_x', 'items' => ['data' => [['subscription' => 'sub_x']]], 'status' => 'unpaid']), ['check' => $nothing]),
        'creates a changed subscription' => $event('customer.subscription.updated', $changed(['id' => 'sub_2', 'customer' => 'cus_2', 'items' => ['data' => []], 'metadata' => ['team_id' => '2']]), ['check' => fn (array $result) => expect($result['rows'])->toHaveKey('subscriptions')]),
        'refuses an expired unknown subscription' => $event('customer.subscription.updated', $changed(['customer' => 'cus_9', 'status' => 'incomplete_expired']), ['check' => $queues('Subscription incomplete expired')]),
        'refuses a changed subscription without a team' => $event('customer.subscription.updated', $changed(['customer' => 'cus_9', 'metadata' => []]), ['check' => $queues('No subscription and team id found')]),
        'ignores a change of an excluded plan' => $event('customer.subscription.updated', $changed(['items' => ['data' => [['plan' => ['id' => 'plan_other']]]]]), ['check' => $nothing]),
        'verifies a paid row without a subscription' => $event('customer.subscription.updated', $changed(['status' => 'trialing']), ['before' => $subscription(1, ['stripe_subscription_id' => null]), 'check' => $queues('VerifyStripeSubscriptionStatusJob')]),
        'keeps the paid subscription when an older one ends' => $event('customer.subscription.deleted', ['id' => 'sub_old', 'customer' => 'cus_1'], ['check' => $nothing]),
        'keeps the recorded subscription' => $event('customer.subscription.created', ['id' => 'sub_old', 'customer' => 'cus_1', 'metadata' => ['team_id' => '1', 'user_id' => '1']], ['check' => $nothing]),
        'ends a subscription' => $event('customer.subscription.deleted', ['id' => 'sub_1', 'customer' => 'cus_1'], ['check' => $saves(['stripe_subscription_id' => 1, 'ended_at' => 1])]),
        'ends one of two subscriptions' => $event('customer.subscription.deleted', ['id' => 'sub_1', 'customer' => 'cus_1'], ['before' => $subscription(3, ['team_id' => 1]), 'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('servers')]),
        'verifies a paid row when a subscription ends' => $event('customer.subscription.deleted', ['id' => 'sub_9', 'customer' => 'cus_4'], ['before' => $subscription(4, ['stripe_invoice_paid' => true]), 'check' => $queues('VerifyStripeSubscriptionStatusJob')]),
        'ignores a paid invoice without a customer' => $unknown('invoice.paid', ['amount_paid' => 500], $nothing),
        'ignores a failed invoice without a customer' => $unknown('invoice.payment_failed', ['id' => 'in_1'], $nothing),
        'refuses a changed subscription without a customer' => $unknown('customer.subscription.updated', $changed(['id' => 'sub_9', 'customer' => null, 'items' => ['data' => []], 'metadata' => []]),
            fn (array $result) => expect($result['rows'])->toBe([])->and(json_encode($result['queued']))->toContain('No subscription and team id found')),
        'ignores the end of an unknown subscription' => $event('customer.subscription.deleted', ['id' => 'sub_9', 'customer' => 'cus_9'], ['check' => $nothing]),

        // Fraud warnings
        'cancels each subscription of a fraud' => $event('radar.early_fraud_warning.created', $fraud, ['http' => [
            $refund, $intent, $owned,
            ['match' => 'starting_after=cus_1', ...$list('customers', [['id' => 'cus_3', 'object' => 'customer']])],
            $list('customers?', [['id' => 'cus_1', 'object' => 'customer']], true),
            $list('subscriptions?customer=cus_1', [$open('sub_1', 'cus_1'), $open('sub_old', 'cus_1', [], 'incomplete_expired')]), $list('subscriptions?customer=cus_3', [$open('sub_3', 'cus_3'), $open('sub_2', 'cus_3', ['team_id' => '2'])]),
            $status('active'), $status('canceled', 'sub_2'),
        ], 'check' => fn (array $result) => expect($calls($result))->toContain('POST https://api.stripe.com/v1/refunds charge=ch_1', 'DELETE https://api.stripe.com/v1/subscriptions/sub_1')->not->toContain('DELETE https://api.stripe.com/v1/subscriptions/sub_3')
            ->and(json_encode($result['queued']))->toContain('their teams have other owners: sub_3', 'subscriptions canceled: sub_1, sub_2')]),
        'cancels a subscription that Stripe lost' => $event('radar.early_fraud_warning.created', $fraud, ['http' => [$refund, $intent, $owned, $list('customers?', []), $list('subscriptions?', []), $error('subscriptions/sub_1', 'resource_missing', 404)], 'check' => $queues('subscriptions canceled: sub_1')]),
        'reports a subscription that it cannot cancel' => $event('radar.early_fraud_warning.created', $fraud, ['http' => [$refund, $intent, $owned, $list('customers?', []), $list('subscriptions?', []), $error('subscriptions/sub_1')], 'check' => $queues('could not cancel subscriptions sub_1')]),
        'reports a fraud without a subscription' => $event('radar.early_fraud_warning.created', $fraud, ['http' => [$refund, $intent, $owned, $list('customers?', []), $list('subscriptions?', [])], 'before' => $subscription(1, ['stripe_subscription_id' => null]), 'check' => $queues('subscription not found')]),
        'reports a refund that fails' => $event('radar.early_fraud_warning.created', $fraud, ['http' => [$error('refunds')], 'check' => $queues('StripeProcessJob error: Stripe says no')]),
        'reports a fraud without a payment' => $event('radar.early_fraud_warning.created', ['id' => 'issfr_1'], ['check' => $queues('The resource ID cannot be null or whitespace')]),

        // Verification
        ...collect(['active', 'past_due', 'canceled', 'incomplete_expired', 'unpaid', 'trialing'])->mapWithKeys(fn (string $name): array => ["verifies a subscription that is $name" => $verify(1, [$status($name)])])->all(),
        'finds the running subscription of a customer' => $verify(4, [$list('subscriptions?', [$open('sub_a', 'cus_4', [], 'canceled'), $open('sub_4', 'cus_4', [], 'past_due')]), $status('past_due', 'sub_4')], ['check' => $saves(['stripe_subscription_id' => 1, 'stripe_past_due' => 1], 4)]),
        'finds the last subscription of a customer' => $verify(4, [$list('subscriptions?', [$open('sub_4', 'cus_4', [], 'canceled')]), $status('canceled', 'sub_4')], ['check' => fn (array $result) => expect($calls($result))->toContain('/v1/subscriptions/sub_4')]),
        'finds no subscription of a customer' => $verify(4, [$list('subscriptions?', [])], ['check' => $nothing]),
        'verifies nothing when the list fails' => $verify(4, [$error('subscriptions')], ['check' => $nothing]),
        'reports a failed verification' => $verify(1, [$error('subscriptions')], ['check' => $queues('failed for subscription ID 1: Stripe says no')]),

        // Failed invoices
        'sends a warning to the admins' => $invoice(4, [$portal, $resend], ['check' => fn (array $result) => expect($calls($result))->toContain('other@example.com', 'billing.stripe.com', 'return_url=')]),
        'sends a warning to each admin' => $invoice(1, [$status('past_due'), $list('invoices?', [['id' => 'in_1', 'object' => 'invoice', 'paid' => true, 'created' => 1]]), $portal, $resend], ['check' => fn (array $result) => expect($calls($result))->toContain('owner@example.com', 'admin@example.com')->not->toContain('member@example.com')]),
        'sends no warning for a paid invoice' => $invoice(1, [$status('past_due'), $list('invoices?', [['id' => 'in_1', 'object' => 'invoice', 'paid' => true, 'created' => 4102444800]])], ['before' => $subscription(1, ['stripe_invoice_paid' => false]), 'check' => $saves(['stripe_invoice_paid' => 1])]),
        // PHP compares with time(), which the tests cannot freeze.
        'accepts a payment of the last hour' => $invoice(1, [$status('past_due'), $list('invoices?', [
            ['id' => 'in_2', 'object' => 'invoice', 'paid' => false, 'created' => $now], ['id' => 'in_1', 'object' => 'invoice', 'paid' => true, 'created' => $now - 3599],
        ])], ['runtimes' => ['go'], 'before' => $subscription(1, ['stripe_invoice_paid' => false]), 'check' => $saves(['stripe_invoice_paid' => 1])]),
        'warns when the payment is an hour old' => $invoice(1, [$status('past_due'), $list('invoices?', [['id' => 'in_1', 'object' => 'invoice', 'paid' => true, 'created' => $now - 3600]]), $portal, $resend],
            ['runtimes' => ['go'], 'before' => $subscription(1, ['stripe_invoice_paid' => false]), 'check' => fn (array $result) => expect($calls($result))->toContain('owner@example.com')]),
        'sends no warning for an active subscription' => $invoice(1, [$status('active')], ['before' => $subscription(1, ['stripe_invoice_paid' => false, 'stripe_past_due' => true]), 'check' => $saves(['stripe_invoice_paid' => 1])]),
        'fails without a portal' => $invoice(1, [$error('')], ['outcome' => 'failed', 'check' => $queues('SubscriptionInvoiceFailedJob failed with: Stripe says no')]),
        'fails without a subscription' => $invoice(2, [], ['outcome' => 'failed', 'check' => $queues('on null')]),
        'sends a reminder' => $case(SubscriptionCheckoutReminderJob::class, ['user' => $model('User', 4), 'checkoutUrl' => 'https://checkout.stripe.com/r/1?a=b&c=d'], ['http' => [$resend], 'check' => fn (array $result) => expect($calls($result))->toContain('other@example.com', 'Finish subscribing')]),
        'fails to send a reminder without a provider' => $case(SubscriptionCheckoutReminderJob::class, ['user' => $model('User', 4), 'checkoutUrl' => 'https://checkout.stripe.com/r/1'], ['outcome' => 'failed', 'before' => fn () => DB::table('instance_settings')->update(['resend_enabled' => false])]),

        // Email of the customer
        'changes the email' => $email([], [$customer], ['check' => fn (array $result) => expect($calls($result))->toContain('POST https://api.stripe.com/v1/customers/cus_1 email=new%2B1%40example.com')]),
        'keeps another email' => $email(['oldEmail' => 'x@example.com'], [$customer], ['check' => fn (array $result) => expect($calls($result))->not->toContain('POST')]),
        'keeps an email that differs in a non-ASCII letter' => $email(['oldEmail' => 'jörg@example.com'], [$stripe('customers/cus_1', ['id' => 'cus_1', 'object' => 'customer', 'email' => 'JÖRG@example.com'])], ['check' => fn (array $result) => expect($calls($result))->not->toContain('POST')]),
        'changes no email for an admin' => $email(['userId' => 2], [], ['check' => $nothing]),
        'changes no email without a subscription' => $email(['team' => $model('Team', 2)], [], ['check' => $nothing]),
        'changes no email on a self-hosted instance' => $email([], [], ['env' => ['COOLIFY_CLOUD' => 'false'] + $env, 'before' => fn () => config(['constants.coolify.self_hosted' => true]), 'check' => $nothing]),
        'tries to change the email again' => $email([], [$error('customers')], ['outcome' => 'retried', 'check' => fn (array $result) => expect($result['retry after'])->toBe(10)]),
    ],
];
