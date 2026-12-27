<?php

use App\Jobs\ServerLimitCheckJob;
use App\Jobs\StripeProcessJob;
use App\Jobs\SubscriptionCheckoutReminderJob;
use App\Jobs\SubscriptionInvoiceFailedJob;
use App\Jobs\VerifyStripeSubscriptionStatusJob;
use App\Models\Server;
use App\Models\Subscription;
use App\Models\Team;
use App\Models\User;
use App\Notifications\Internal\GeneralNotification;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Queue;
use Stripe\Customer;
use Stripe\Event;
use Stripe\PaymentIntent;
use Stripe\Service\CustomerService;
use Stripe\Service\PaymentIntentService;
use Stripe\Service\RefundService;
use Stripe\Service\SubscriptionService;
use Stripe\StripeClient;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('constants.coolify.self_hosted', false);
    config()->set('subscription.provider', 'stripe');
    config()->set('subscription.stripe_api_key', 'sk_test_fake');
    config()->set('subscription.stripe_excluded_plans', '');

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
});

describe('customer.subscription.created does not fall through to updated', function () {
    test('created event creates subscription without setting stripe_invoice_paid to true', function () {
        Queue::fake();

        $event = [
            'type' => 'customer.subscription.created',
            'data' => [
                'object' => [
                    'customer' => 'cus_new_123',
                    'id' => 'sub_new_123',
                    'metadata' => [
                        'team_id' => $this->team->id,
                        'user_id' => $this->user->id,
                    ],
                ],
            ],
        ];

        $job = new StripeProcessJob($event);
        $job->handle();

        $subscription = Subscription::where('team_id', $this->team->id)->first();

        expect($subscription)->not->toBeNull();
        expect($subscription->stripe_subscription_id)->toBe('sub_new_123');
        expect($subscription->stripe_customer_id)->toBe('cus_new_123');
        // Critical: stripe_invoice_paid must remain false — payment not yet confirmed
        expect($subscription->stripe_invoice_paid)->toBeFalsy();
    });

    test('created event cannot overwrite a different recorded subscription', function () {
        Queue::fake();

        $rootTeam = Team::factory()->create(['id' => 0]);
        $rootTeam->discordNotificationSettings()->update(['discord_enabled' => true]);
        Notification::fake();

        Subscription::create([
            'team_id' => $this->team->id,
            'stripe_subscription_id' => 'sub_old',
            'stripe_customer_id' => 'cus_old',
            'stripe_invoice_paid' => true,
        ]);

        $event = [
            'type' => 'customer.subscription.created',
            'data' => [
                'object' => [
                    'customer' => 'cus_new_123',
                    'id' => 'sub_new_123',
                    'metadata' => [
                        'team_id' => $this->team->id,
                        'user_id' => $this->user->id,
                    ],
                ],
            ],
        ];

        $job = new StripeProcessJob($event);
        $job->handle();

        expect(Subscription::where('team_id', $this->team->id)->count())->toBe(1);
        $subscription = Subscription::where('team_id', $this->team->id)->first();
        expect($subscription->stripe_subscription_id)->toBe('sub_old');
        expect($subscription->stripe_customer_id)->toBe('cus_old');
        expect($subscription->stripe_invoice_paid)->toBeTruthy();

        Notification::assertSentTo($rootTeam, GeneralNotification::class, function (GeneralNotification $notification) {
            return str_contains($notification->message, 'StripeProcessJob error:')
                && str_contains($notification->message, 'cus_old')
                && str_contains($notification->message, 'cus_new_123');
        });
    });

    test('created event rejects a pending record with a different stripe customer id', function () {
        Queue::fake();

        $rootTeam = Team::factory()->create(['id' => 0]);
        $rootTeam->discordNotificationSettings()->update(['discord_enabled' => true]);
        Notification::fake();

        Subscription::create([
            'team_id' => $this->team->id,
            'stripe_customer_id' => 'cus_pending',
            'stripe_invoice_paid' => false,
        ]);

        (new StripeProcessJob(['type' => 'customer.subscription.created', 'data' => ['object' => [
            'id' => 'sub_other',
            'customer' => 'cus_other',
            'metadata' => ['team_id' => $this->team->id, 'user_id' => $this->user->id],
        ]]]))->handle();

        $subscription = $this->team->subscription()->first();
        expect($subscription->stripe_subscription_id)->toBeNull()
            ->and($subscription->stripe_customer_id)->toBe('cus_pending')
            ->and($subscription->stripe_invoice_paid)->toBeFalsy();

        Notification::assertSentTo($rootTeam, GeneralNotification::class, function (GeneralNotification $notification) {
            return str_contains($notification->message, 'StripeProcessJob error:')
                && str_contains($notification->message, 'cus_pending')
                && str_contains($notification->message, 'cus_other');
        });
    });
});

describe('checkout.session.completed', function () {
    test('creates subscription for new team', function () {
        Queue::fake();

        $event = [
            'type' => 'checkout.session.completed',
            'data' => [
                'object' => [
                    'mode' => 'subscription',
                    'client_reference_id' => $this->user->id.':'.$this->team->id,
                    'subscription' => 'sub_checkout_123',
                    'customer' => 'cus_checkout_123',
                ],
            ],
        ];

        $job = new StripeProcessJob($event);
        $job->handle();

        $subscription = Subscription::where('team_id', $this->team->id)->first();
        expect($subscription)->not->toBeNull();
        expect($subscription->stripe_invoice_paid)->toBeTruthy();
    });

    test('updates existing subscription instead of duplicating', function () {
        Queue::fake();

        Subscription::create([
            'team_id' => $this->team->id,
            'stripe_subscription_id' => 'sub_old',
            'stripe_customer_id' => 'cus_old',
            'stripe_invoice_paid' => false,
        ]);

        $event = [
            'type' => 'checkout.session.completed',
            'data' => [
                'object' => [
                    'mode' => 'subscription',
                    'client_reference_id' => $this->user->id.':'.$this->team->id,
                    'subscription' => 'sub_checkout_new',
                    'customer' => 'cus_checkout_new',
                ],
            ],
        ];

        $job = new StripeProcessJob($event);
        $job->handle();

        expect(Subscription::where('team_id', $this->team->id)->count())->toBe(1);
        $subscription = Subscription::where('team_id', $this->team->id)->first();
        expect($subscription->stripe_subscription_id)->toBe('sub_checkout_new');
        expect($subscription->stripe_invoice_paid)->toBeTruthy();
    });

    test('ignores a completed session that is not a subscription checkout of the team', function (string $mode, ?string $subscriptionId, string $reference) {
        Queue::fake();
        $subscription = Subscription::create([
            'team_id' => $this->team->id,
            'stripe_subscription_id' => 'sub_team',
            'stripe_customer_id' => 'cus_team',
            'stripe_invoice_paid' => true,
        ]);
        $reference = str_replace(['{user}', '{team}'], [$this->user->id, $this->team->id], $reference);

        (new StripeProcessJob(['type' => 'checkout.session.completed', 'data' => ['object' => [
            'mode' => $mode,
            'client_reference_id' => $reference,
            'subscription' => $subscriptionId,
            'customer' => 'cus_payer',
        ]]]))->handle();

        expect($subscription->fresh()->only(['stripe_subscription_id', 'stripe_customer_id']))
            ->toBe(['stripe_subscription_id' => 'sub_team', 'stripe_customer_id' => 'cus_team'])
            ->and(Subscription::count())->toBe(1);
    })->with([
        'one-time payment with a bare reference' => ['payment', null, '{team}'],
        'recurring link with a bare reference' => ['subscription', 'sub_link', '{team}'],
        'one-time payment with a user and team reference' => ['payment', null, '{user}:{team}'],
        'subscription session without a subscription' => ['subscription', null, '{user}:{team}'],
    ]);
});

describe('customer.subscription.updated clamps quantity to subscription bounds', function () {
    test('quantity below MIN is clamped to 2', function () {
        Queue::fake();

        Subscription::create([
            'team_id' => $this->team->id,
            'stripe_subscription_id' => 'sub_existing',
            'stripe_customer_id' => 'cus_min_clamp_test',
            'stripe_invoice_paid' => true,
        ]);

        $event = [
            'type' => 'customer.subscription.updated',
            'data' => [
                'object' => [
                    'customer' => 'cus_min_clamp_test',
                    'id' => 'sub_existing',
                    'status' => 'active',
                    'metadata' => [
                        'team_id' => $this->team->id,
                        'user_id' => $this->user->id,
                    ],
                    'items' => [
                        'data' => [[
                            'subscription' => 'sub_existing',
                            'plan' => ['id' => 'price_dynamic_monthly'],
                            'price' => ['lookup_key' => 'dynamic_monthly'],
                            'quantity' => 1,
                        ]],
                    ],
                    'cancel_at_period_end' => false,
                    'cancellation_details' => ['feedback' => null, 'comment' => null],
                ],
            ],
        ];

        $job = new StripeProcessJob($event);
        $job->handle();

        $this->team->refresh();
        expect($this->team->custom_server_limit)->toBe(2);

        Queue::assertPushed(ServerLimitCheckJob::class);
    });

    test('quantity exceeding MAX is clamped to 100', function () {
        Queue::fake();

        Subscription::create([
            'team_id' => $this->team->id,
            'stripe_subscription_id' => 'sub_existing',
            'stripe_customer_id' => 'cus_clamp_test',
            'stripe_invoice_paid' => true,
        ]);

        $event = [
            'type' => 'customer.subscription.updated',
            'data' => [
                'object' => [
                    'customer' => 'cus_clamp_test',
                    'id' => 'sub_existing',
                    'status' => 'active',
                    'metadata' => [
                        'team_id' => $this->team->id,
                        'user_id' => $this->user->id,
                    ],
                    'items' => [
                        'data' => [[
                            'subscription' => 'sub_existing',
                            'plan' => ['id' => 'price_dynamic_monthly'],
                            'price' => ['lookup_key' => 'dynamic_monthly'],
                            'quantity' => 999,
                        ]],
                    ],
                    'cancel_at_period_end' => false,
                    'cancellation_details' => ['feedback' => null, 'comment' => null],
                ],
            ],
        ];

        $job = new StripeProcessJob($event);
        $job->handle();

        $this->team->refresh();
        expect($this->team->custom_server_limit)->toBe(100);

        Queue::assertPushed(ServerLimitCheckJob::class);
    });
});

describe('ServerLimitCheckJob dispatch is guarded by team check', function () {
    test('does not dispatch ServerLimitCheckJob when team is null', function () {
        Queue::fake();

        // Create subscription without a valid team relationship
        $subscription = Subscription::create([
            'team_id' => 99999,
            'stripe_subscription_id' => 'sub_orphan',
            'stripe_customer_id' => 'cus_orphan_test',
            'stripe_invoice_paid' => true,
        ]);

        $event = [
            'type' => 'customer.subscription.updated',
            'data' => [
                'object' => [
                    'customer' => 'cus_orphan_test',
                    'id' => 'sub_orphan',
                    'status' => 'active',
                    'metadata' => [
                        'team_id' => null,
                        'user_id' => null,
                    ],
                    'items' => [
                        'data' => [[
                            'subscription' => 'sub_orphan',
                            'plan' => ['id' => 'price_dynamic_monthly'],
                            'price' => ['lookup_key' => 'dynamic_monthly'],
                            'quantity' => 5,
                        ]],
                    ],
                    'cancel_at_period_end' => false,
                    'cancellation_details' => ['feedback' => null, 'comment' => null],
                ],
            ],
        ];

        $job = new StripeProcessJob($event);
        $job->handle();

        Queue::assertNotPushed(ServerLimitCheckJob::class);
    });
});

describe('missing subscription Stripe webhooks are ignored', function () {
    test('does not send internal notifications or queue follow-up jobs', function (array $event) {
        Queue::fake();

        $rootTeam = Team::factory()->create(['id' => 0]);
        $rootTeam->discordNotificationSettings()->update(['discord_enabled' => true]);

        Notification::fake();

        $job = new StripeProcessJob($event);
        $job->handle();

        Notification::assertNothingSent();
        Notification::assertNotSentTo($rootTeam, GeneralNotification::class);
        Queue::assertNotPushed(SubscriptionInvoiceFailedJob::class);
        Queue::assertNotPushed(VerifyStripeSubscriptionStatusJob::class);
    })->with([
        'invoice paid' => [[
            'type' => 'invoice.paid',
            'data' => [
                'object' => [
                    'customer' => 'cus_missing_invoice_paid',
                    'amount_paid' => 1000,
                    'subscription' => 'sub_missing_invoice_paid',
                    'lines' => [
                        'data' => [[
                            'plan' => ['id' => 'price_dynamic_monthly'],
                        ]],
                    ],
                ],
            ],
        ]],
        'invoice payment failed' => [[
            'type' => 'invoice.payment_failed',
            'data' => [
                'object' => [
                    'customer' => 'cus_missing_invoice_payment_failed',
                    'id' => 'in_missing_invoice_payment_failed',
                    'payment_intent' => null,
                ],
            ],
        ]],
        'payment intent payment failed' => [[
            'type' => 'payment_intent.payment_failed',
            'data' => [
                'object' => [
                    'customer' => 'cus_missing_payment_intent_failed',
                ],
            ],
        ]],
        'customer subscription deleted' => [[
            'type' => 'customer.subscription.deleted',
            'data' => [
                'object' => [
                    'customer' => 'cus_missing_subscription_deleted',
                    'id' => 'sub_missing_subscription_deleted',
                ],
            ],
        ]],
    ]);
});

test('late repeated subscription created events preserve confirmed payment', function () {
    Queue::fake();
    $completed = ['type' => 'checkout.session.completed', 'data' => ['object' => [
        'mode' => 'subscription',
        'client_reference_id' => $this->user->id.':'.$this->team->id,
        'subscription' => 'sub_paid', 'customer' => 'cus_paid',
    ]]];
    (new StripeProcessJob($completed))->handle();
    $created = ['type' => 'customer.subscription.created', 'data' => ['object' => [
        'id' => 'sub_paid', 'customer' => 'cus_paid',
        'metadata' => ['team_id' => $this->team->id, 'user_id' => $this->user->id],
    ]]];
    foreach (range(1, 2) as $attempt) {
        (new StripeProcessJob($created))->handle();
        expect($this->team->subscription()->first()->stripe_invoice_paid)->toBeTruthy();
    }
    expect($this->team->subscription()->count())->toBe(1);
});

test('created event fills a pending customer record without granting access', function () {
    Queue::fake();
    Subscription::create(['team_id' => $this->team->id, 'stripe_customer_id' => 'cus_pending', 'stripe_invoice_paid' => false]);
    (new StripeProcessJob(['type' => 'customer.subscription.created', 'data' => ['object' => [
        'id' => 'sub_pending', 'customer' => 'cus_pending',
        'metadata' => ['team_id' => $this->team->id, 'user_id' => $this->user->id],
    ]]]))->handle();
    expect($this->team->subscription()->first()->stripe_subscription_id)->toBe('sub_pending')
        ->and($this->team->subscription()->first()->stripe_invoice_paid)->toBeFalsy();
});

test('customer.subscription.deleted ends only the deleted row of a team with duplicate rows', function () {
    Server::flushIdentityMap();
    $active = Subscription::create([
        'team_id' => $this->team->id,
        'stripe_customer_id' => 'cus_dup',
        'stripe_subscription_id' => 'sub_active',
        'stripe_invoice_paid' => true,
    ]);
    $deleted = Subscription::create([
        'team_id' => $this->team->id,
        'stripe_customer_id' => 'cus_dup',
        'stripe_subscription_id' => 'sub_deleted',
        'stripe_invoice_paid' => true,
    ]);
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $server->settings()->update(['is_usable' => true, 'is_reachable' => true]);

    (new StripeProcessJob(['type' => 'customer.subscription.deleted', 'data' => ['object' => [
        'customer' => 'cus_dup',
        'id' => 'sub_deleted',
    ]]]))->handle();

    expect($active->fresh()->stripe_subscription_id)->toBe('sub_active')
        ->and($active->fresh()->stripe_invoice_paid)->toBeTruthy()
        ->and($active->fresh()->ended_at)->toBeNull()
        ->and($deleted->fresh()->stripe_subscription_id)->toBeNull()
        ->and($deleted->fresh()->ended_at)->not->toBeNull()
        ->and($server->settings()->first()->is_usable)->toBeTruthy()
        ->and($server->settings()->first()->is_reachable)->toBeTruthy();
});

test('an early fraud warning refunds and cancels every subscription of the email', function () {
    Server::flushIdentityMap();
    $endedRow = Subscription::create([
        'team_id' => Team::factory()->create()->id,
        'stripe_customer_id' => 'cus_fraud',
        'stripe_subscription_id' => null,
        'stripe_invoice_paid' => false,
    ]);
    $subscription = Subscription::create([
        'team_id' => $this->team->id,
        'stripe_customer_id' => 'cus_fraud',
        'stripe_subscription_id' => 'sub_fraud',
        'stripe_invoice_paid' => true,
    ]);
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $server->settings()->update(['is_usable' => true]);
    $lookup = fakeOpenStripeSubscriptions([['id' => 'sub_fraud', 'status' => 'active'], ['id' => 'sub_other_customer', 'status' => 'active']]);

    $stripe = Mockery::mock(StripeClient::class);
    $stripe->refunds = Mockery::mock(RefundService::class);
    $stripe->refunds->shouldReceive('create')->once()->with(['charge' => 'ch_fraud']);
    $stripe->paymentIntents = Mockery::mock(PaymentIntentService::class);
    $stripe->paymentIntents->shouldReceive('retrieve')->with('pi_fraud', [])->andReturn(PaymentIntent::constructFrom(['id' => 'pi_fraud', 'customer' => 'cus_fraud']));
    $stripe->customers = Mockery::mock(CustomerService::class);
    $stripe->customers->shouldReceive('retrieve')->with('cus_fraud')->andReturn(Customer::constructFrom(['id' => 'cus_fraud', 'email' => 'fraud@example.com']));
    $stripe->subscriptions = Mockery::mock(SubscriptionService::class);
    $stripe->subscriptions->shouldReceive('retrieve')->andReturnUsing(fn (string $id) => Stripe\Subscription::constructFrom(['id' => $id, 'status' => 'active']));
    $stripe->subscriptions->shouldReceive('cancel')->once()->with('sub_fraud', []);
    $stripe->subscriptions->shouldReceive('cancel')->once()->with('sub_other_customer', []);
    app()->instance(StripeClient::class, $stripe);

    (new StripeProcessJob(['type' => 'radar.early_fraud_warning.created', 'data' => ['object' => [
        'id' => 'issfr_1',
        'charge' => 'ch_fraud',
        'payment_intent' => 'pi_fraud',
    ]]]))->handle();

    $lookup->shouldHaveReceived('handle')->with(['fraud@example.com'], ['cus_fraud']);
    expect($subscription->fresh()->stripe_subscription_id)->toBeNull()
        ->and($subscription->fresh()->stripe_invoice_paid)->toBeFalsy()
        ->and($subscription->fresh()->ended_at)->not->toBeNull()
        ->and($endedRow->fresh()->stripe_subscription_id)->toBeNull()
        ->and($server->settings()->first()->is_usable)->toBeFalsy();
});

test('an early fraud warning keeps a same-email subscription of a team that shares no owner with the charged team', function () {
    Server::flushIdentityMap();
    $subscribe = fn (Team $team, string $suffix) => Subscription::create([
        'team_id' => $team->id,
        'stripe_customer_id' => "cus_{$suffix}",
        'stripe_subscription_id' => "sub_{$suffix}",
        'stripe_invoice_paid' => true,
    ]);
    $subscribe($this->team, 'fraud');
    $sameOwnerTeam = Team::factory()->create();
    $sameOwnerTeam->members()->attach($this->user->id, ['role' => 'owner']);
    $sameOwner = $subscribe($sameOwnerTeam, 'same_owner');
    $otherOwnerTeam = Team::factory()->create();
    $otherOwnerTeam->members()->attach(User::factory()->create()->id, ['role' => 'owner']);
    $otherOwner = $subscribe($otherOwnerTeam, 'other_owner');
    $server = Server::factory()->create(['team_id' => $otherOwnerTeam->id]);
    $server->settings()->update(['is_usable' => true]);
    fakeOpenStripeSubscriptions([
        ['id' => 'sub_fraud', 'customer' => 'cus_fraud', 'status' => 'active'],
        ['id' => 'sub_same_owner', 'customer' => 'cus_same_owner', 'status' => 'active'],
        ['id' => 'sub_other_owner', 'customer' => 'cus_other_owner', 'status' => 'active'],
    ]);

    $stripe = Mockery::mock(StripeClient::class);
    $stripe->refunds = Mockery::mock(RefundService::class);
    $stripe->refunds->shouldReceive('create')->once()->with(['charge' => 'ch_fraud']);
    $stripe->paymentIntents = Mockery::mock(PaymentIntentService::class);
    $stripe->paymentIntents->shouldReceive('retrieve')->with('pi_fraud', [])->andReturn(PaymentIntent::constructFrom(['id' => 'pi_fraud', 'customer' => 'cus_fraud']));
    $stripe->customers = Mockery::mock(CustomerService::class);
    $stripe->customers->shouldReceive('retrieve')->with('cus_fraud')->andReturn(Customer::constructFrom(['id' => 'cus_fraud', 'email' => 'fraud@example.com']));
    $stripe->subscriptions = Mockery::mock(SubscriptionService::class);
    $stripe->subscriptions->shouldReceive('retrieve')->andReturnUsing(fn (string $id) => Stripe\Subscription::constructFrom(['id' => $id, 'status' => 'active']));
    $stripe->subscriptions->shouldReceive('cancel')->once()->with('sub_fraud', []);
    $stripe->subscriptions->shouldReceive('cancel')->once()->with('sub_same_owner', []);
    $stripe->subscriptions->shouldNotReceive('cancel')->with('sub_other_owner', []);
    app()->instance(StripeClient::class, $stripe);

    (new StripeProcessJob(['type' => 'radar.early_fraud_warning.created', 'data' => ['object' => [
        'id' => 'issfr_1',
        'charge' => 'ch_fraud',
        'payment_intent' => 'pi_fraud',
    ]]]))->handle();

    expect($sameOwner->fresh()->stripe_invoice_paid)->toBeFalsy()
        ->and($otherOwner->fresh()->stripe_subscription_id)->toBe('sub_other_owner')
        ->and($otherOwner->fresh()->stripe_invoice_paid)->toBeTruthy()
        ->and($server->settings()->first()->is_usable)->toBeTruthy();
});

test('customer.subscription.updated of another subscription does not change a paying team', function (string $status, string $customerId) {
    Queue::fake();
    Server::flushIdentityMap();
    $this->team->update(['custom_server_limit' => 5]);
    $recorded = Subscription::create([
        'team_id' => $this->team->id,
        'stripe_customer_id' => 'cus_team',
        'stripe_subscription_id' => 'sub_team',
        'stripe_plan_id' => 'price_yearly',
        'stripe_invoice_paid' => true,
    ]);
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $server->settings()->update(['is_usable' => true, 'is_reachable' => true]);

    (new StripeProcessJob(['type' => 'customer.subscription.updated', 'data' => ['object' => [
        'id' => 'sub_other',
        'customer' => $customerId,
        'status' => $status,
        'cancel_at_period_end' => true,
        'metadata' => ['team_id' => $this->team->id, 'user_id' => $this->user->id],
        'items' => ['data' => [[
            'subscription' => 'sub_other',
            'plan' => ['id' => 'price_monthly'],
            'price' => ['lookup_key' => 'dynamic-monthly'],
            'quantity' => 2,
        ]]],
    ]]]))->handle();

    expect($this->team->fresh()->custom_server_limit)->toBe(5)
        ->and($recorded->fresh()->only(['stripe_subscription_id', 'stripe_plan_id']))->toBe(['stripe_subscription_id' => 'sub_team', 'stripe_plan_id' => 'price_yearly'])
        ->and($recorded->fresh()->stripe_cancel_at_period_end)->toBeFalsy()
        ->and($recorded->fresh()->stripe_invoice_paid)->toBeTruthy()
        ->and($server->settings()->first()->is_usable)->toBeTruthy();
    Queue::assertNotPushed(ServerLimitCheckJob::class);
})->with([
    'active on the team customer' => ['active', 'cus_team'],
    'past due on the team customer' => ['past_due', 'cus_team'],
    'unpaid on the team customer' => ['unpaid', 'cus_team'],
    'unpaid on another customer with the team metadata' => ['unpaid', 'cus_other'],
]);

test('customer.subscription.updated of the recorded subscription still changes the team', function () {
    Queue::fake();
    $this->team->update(['custom_server_limit' => 5]);
    $recorded = Subscription::create([
        'team_id' => $this->team->id,
        'stripe_customer_id' => 'cus_team',
        'stripe_subscription_id' => 'sub_team',
        'stripe_invoice_paid' => true,
    ]);

    (new StripeProcessJob(['type' => 'customer.subscription.updated', 'data' => ['object' => [
        'id' => 'sub_team',
        'customer' => 'cus_team',
        'status' => 'active',
        'cancel_at_period_end' => true,
        'items' => ['data' => [[
            'subscription' => 'sub_team',
            'plan' => ['id' => 'price_monthly'],
            'price' => ['lookup_key' => 'dynamic-monthly'],
            'quantity' => 3,
        ]]],
    ]]]))->handle();

    expect($this->team->fresh()->custom_server_limit)->toBe(3)
        ->and($recorded->fresh()->stripe_plan_id)->toBe('price_monthly')
        ->and($recorded->fresh()->stripe_cancel_at_period_end)->toBeTruthy();
});

describe('checkout.session.expired', function () {
    beforeEach(function () {
        Queue::fake([SubscriptionCheckoutReminderJob::class]);
        Subscription::create([
            'team_id' => $this->team->id,
            'stripe_customer_id' => 'cus_TestExpiredCheckout',
            'stripe_invoice_paid' => false,
        ]);
    });

    function expiredCheckoutEvent(string $clientReferenceId, ?string $recoveryUrl = 'https://buy.stripe.com/r/test_recoveryabc123'): Event
    {
        $payload = json_decode(file_get_contents(base_path('tests/Fixtures/stripe/checkout.session.expired.json')), true);
        $payload['data']['object']['client_reference_id'] = $clientReferenceId;
        if ($recoveryUrl === null) {
            $payload['data']['object']['after_expiration'] = null;
        }

        return Event::constructFrom($payload);
    }

    test('queues one reminder with the recovery url to the user who started checkout', function () {
        (new StripeProcessJob(expiredCheckoutEvent("{$this->user->id}:{$this->team->id}")))->handle();

        Queue::assertPushed(SubscriptionCheckoutReminderJob::class, 1);
        Queue::assertPushed(SubscriptionCheckoutReminderJob::class, fn ($job) => $job->user->is($this->user)
            && $job->checkoutUrl === 'https://buy.stripe.com/r/test_recoveryabc123');
        expect($this->team->subscription()->first()->stripe_checkout_reminder_sent_at)->not->toBeNull();
    });

    test('falls back to the subscription page without a recovery url', function () {
        (new StripeProcessJob(expiredCheckoutEvent("{$this->user->id}:{$this->team->id}", null)))->handle();

        Queue::assertPushed(SubscriptionCheckoutReminderJob::class, fn ($job) => $job->checkoutUrl === route('subscription.index'));
    });

    test('does not remind a team that is already subscribed', function () {
        $this->team->subscription()->update(['stripe_invoice_paid' => true]);

        (new StripeProcessJob(expiredCheckoutEvent("{$this->user->id}:{$this->team->id}")))->handle();

        Queue::assertNotPushed(SubscriptionCheckoutReminderJob::class);
    });

    test('sends at most one reminder per team in 7 days', function () {
        $event = expiredCheckoutEvent("{$this->user->id}:{$this->team->id}");

        (new StripeProcessJob($event))->handle();
        $this->travel(6)->days();
        (new StripeProcessJob($event))->handle();
        Queue::assertPushed(SubscriptionCheckoutReminderJob::class, 1);

        $this->travel(2)->days();
        (new StripeProcessJob($event))->handle();
        Queue::assertPushed(SubscriptionCheckoutReminderJob::class, 2);
    });

    test('ignores unknown or unauthorized client reference ids', function (string $clientReferenceId) {
        (new StripeProcessJob(expiredCheckoutEvent($clientReferenceId)))->handle();

        Queue::assertNotPushed(SubscriptionCheckoutReminderJob::class);
    })->with([
        'unknown team' => fn () => "{$this->user->id}:999999",
        'user not in team' => fn () => "999999:{$this->team->id}",
        'member role' => function () {
            $member = User::factory()->create();
            $this->team->members()->attach($member->id, ['role' => 'member']);

            return "{$member->id}:{$this->team->id}";
        },
    ]);

    test('does nothing on self-hosted instances', function () {
        config()->set('constants.coolify.self_hosted', true);

        (new StripeProcessJob(expiredCheckoutEvent("{$this->user->id}:{$this->team->id}")))->handle();

        Queue::assertNotPushed(SubscriptionCheckoutReminderJob::class);
        expect($this->team->subscription()->first()->stripe_checkout_reminder_sent_at)->toBeNull();
    });
});

describe('paid rows without a Stripe subscription ID', function () {
    beforeEach(function () {
        $this->unlinked = Subscription::create([
            'team_id' => $this->team->id,
            'stripe_customer_id' => 'cus_unlinked',
            'stripe_subscription_id' => null,
            'stripe_invoice_paid' => true,
        ]);

        $this->stripeSubscriptions = Mockery::mock(SubscriptionService::class);
        $stripe = Mockery::mock(StripeClient::class);
        $stripe->subscriptions = $this->stripeSubscriptions;
        $this->instance(StripeClient::class, $stripe);
    });

    test('a deleted event of the customer ends the row', function () {
        $this->stripeSubscriptions->shouldReceive('all')->andReturn((object) ['data' => [
            (object) ['id' => 'sub_canceled', 'status' => 'canceled'],
        ]]);
        $this->stripeSubscriptions->shouldReceive('retrieve')->with('sub_canceled')->andReturn((object) [
            'status' => 'canceled',
            'cancel_at_period_end' => false,
        ]);

        (new StripeProcessJob(['type' => 'customer.subscription.deleted', 'data' => ['object' => [
            'customer' => 'cus_unlinked',
            'id' => 'sub_canceled',
        ]]]))->handle();

        expect($this->unlinked->fresh()->stripe_invoice_paid)->toBeFalsy()
            ->and($this->unlinked->fresh()->stripe_subscription_id)->toBeNull();
    });

    test('an updated event of the customer links the active subscription', function () {
        $this->stripeSubscriptions->shouldReceive('all')->andReturn((object) ['data' => [
            (object) ['id' => 'sub_old', 'status' => 'canceled'],
            (object) ['id' => 'sub_live', 'status' => 'active'],
        ]]);
        $this->stripeSubscriptions->shouldReceive('retrieve')->with('sub_live')->andReturn((object) [
            'status' => 'active',
            'cancel_at_period_end' => false,
        ]);

        (new StripeProcessJob(['type' => 'customer.subscription.updated', 'data' => ['object' => [
            'id' => 'sub_live',
            'customer' => 'cus_unlinked',
            'status' => 'active',
            'cancel_at_period_end' => false,
            'items' => ['data' => [['plan' => ['id' => 'price_monthly'], 'price' => ['lookup_key' => 'monthly']]]],
        ]]]))->handle();

        expect($this->unlinked->fresh()->stripe_subscription_id)->toBe('sub_live')
            ->and($this->unlinked->fresh()->stripe_invoice_paid)->toBeTruthy();
    });
});

test('an event without a customer changes no subscription', function (string $type, array $object, ?string $storedCustomer) {
    Queue::fake();
    $subscription = Subscription::create([
        'team_id' => $this->team->id,
        'stripe_customer_id' => $storedCustomer,
        'stripe_subscription_id' => 'sub_other',
        'stripe_invoice_paid' => false,
    ]);
    $before = $subscription->fresh()->getAttributes();

    fakeOpenStripeSubscriptions([]);
    $stripe = Mockery::mock(StripeClient::class);
    $stripe->refunds = Mockery::mock(RefundService::class);
    $stripe->refunds->shouldReceive('create');
    $stripe->paymentIntents = Mockery::mock(PaymentIntentService::class);
    $stripe->paymentIntents->shouldReceive('retrieve')->andReturn(PaymentIntent::constructFrom(['id' => 'pi_1', 'customer' => null, 'status' => 'canceled']));
    $stripe->subscriptions = Mockery::mock(SubscriptionService::class);
    $stripe->subscriptions->shouldReceive('retrieve')->andReturnUsing(fn (string $id) => Stripe\Subscription::constructFrom(['id' => $id, 'status' => 'active']));
    $stripe->subscriptions->shouldNotReceive('cancel');
    app()->instance(StripeClient::class, $stripe);

    (new StripeProcessJob(['type' => $type, 'data' => ['object' => $object]]))->handle();

    expect($subscription->fresh()->getAttributes())->toBe($before);
    Queue::assertNotPushed(SubscriptionInvoiceFailedJob::class);
})->with([
    'invoice paid' => ['invoice.paid', ['id' => 'in_1', 'customer' => null]],
    'invoice failed' => ['invoice.payment_failed', ['id' => 'in_1', 'customer' => null]],
    'subscription updated' => ['customer.subscription.updated', ['id' => 'sub_other', 'customer' => null, 'status' => 'active']],
    'subscription deleted' => ['customer.subscription.deleted', ['id' => 'sub_other', 'customer' => null]],
    'fraud warning' => ['radar.early_fraud_warning.created', ['id' => 'issfr_1', 'charge' => 'ch_1', 'payment_intent' => 'pi_1']],
])->with(['no stored customer' => [null], 'empty stored customer' => ['']]);

test('a subscription event without a customer does not change the subscription of the team in its metadata', function (string $type, ?string $customer, array $stored) {
    Queue::fake();
    $subscription = Subscription::create(['team_id' => $this->team->id, ...$stored]);
    $before = $subscription->fresh()->getAttributes();

    (new StripeProcessJob(['type' => $type, 'data' => ['object' => [
        'id' => 'sub_B',
        'customer' => $customer,
        'status' => 'unpaid',
        'cancel_at_period_end' => false,
        'plan' => ['id' => 'price_1'],
        'metadata' => ['team_id' => $this->team->id, 'user_id' => $this->user->id],
    ]]]))->handle();

    expect($subscription->fresh()->getAttributes())->toBe($before);
})->with([
    'updated, paying team' => ['customer.subscription.updated', null, ['stripe_customer_id' => 'cus_B', 'stripe_subscription_id' => 'sub_B', 'stripe_invoice_paid' => true]],
    'updated, paying team, empty customer' => ['customer.subscription.updated', '', ['stripe_customer_id' => 'cus_B', 'stripe_subscription_id' => 'sub_B', 'stripe_invoice_paid' => true]],
    'created, team without a customer' => ['customer.subscription.created', null, ['stripe_customer_id' => null, 'stripe_subscription_id' => null, 'stripe_invoice_paid' => false]],
]);

test('a subscription event without a customer creates no subscription', function (string $type) {
    Queue::fake();

    (new StripeProcessJob(['type' => $type, 'data' => ['object' => [
        'id' => 'sub_B',
        'customer' => null,
        'status' => 'active',
        'cancel_at_period_end' => false,
        'plan' => ['id' => 'price_1'],
        'metadata' => ['team_id' => $this->team->id, 'user_id' => $this->user->id],
    ]]]))->handle();

    expect(Subscription::where('team_id', $this->team->id)->exists())->toBeFalse();
})->with(['customer.subscription.created', 'customer.subscription.updated']);
