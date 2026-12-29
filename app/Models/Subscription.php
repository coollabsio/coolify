<?php

namespace App\Models;

use App\Jobs\CheckRestoredServerIpJob;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;

class Subscription extends Model
{
    use HasFactory;

    protected $fillable = [
        'team_id',
        'stripe_invoice_paid',
        'stripe_subscription_id',
        'stripe_customer_id',
        'stripe_cancel_at_period_end',
        'stripe_plan_id',
        'stripe_feedback',
        'stripe_comment',
        'stripe_trial_already_ended',
        'stripe_past_due',
        'stripe_refunded_at',
    ];

    protected function casts(): array
    {
        return [
            'stripe_cancel_at_period_end' => 'boolean',
            'stripe_invoice_paid' => 'boolean',
            'stripe_past_due' => 'boolean',
            'stripe_trial_already_ended' => 'boolean',
            'stripe_refunded_at' => 'datetime',
            'ended_at' => 'datetime',
            'stripe_checkout_reminder_sent_at' => 'datetime',
        ];
    }

    /**
     * ended_at marks when the team stopped paying, which starts the data retention period.
     * A past-due subscription is still in dunning, so it counts as paying.
     */
    protected static function booted(): void
    {
        static::saving(function (Subscription $subscription): void {
            if ($subscription->isPaying()) {
                $subscription->ended_at = null;
            } elseif ($subscription->ended_at === null) {
                $subscription->ended_at = now();
            }
        });
        // Paying again puts back the server IPs that the cloud cleanup replaced while the team did not pay.
        static::saved(function (Subscription $subscription): void {
            if ($subscription->isPaying() && ($subscription->wasRecentlyCreated || $subscription->wasChanged(['stripe_invoice_paid', 'stripe_past_due']))) {
                foreach ($subscription->team?->servers ?? [] as $server) {
                    try {
                        if ($server->restorePreviousIp()) {
                            CheckRestoredServerIpJob::dispatch($server);
                        }
                    } catch (\Throwable $e) {
                        report($e);
                    }
                }
            }
        });
    }

    public function isPaying(): bool
    {
        return (bool) $this->stripe_invoice_paid || (bool) $this->stripe_past_due;
    }

    public function team()
    {
        return $this->belongsTo(Team::class);
    }

    public function billingInterval(): string
    {
        if ($this->stripe_plan_id) {
            $configKey = collect(config('subscription'))
                ->search($this->stripe_plan_id);

            if ($configKey && str($configKey)->contains('yearly')) {
                return 'yearly';
            }
        }

        return 'monthly';
    }

    public function type()
    {
        if (isStripe()) {
            if (! $this->stripe_plan_id) {
                return 'zero';
            }
            $subscription = Subscription::where('id', $this->id)->first();
            if (! $subscription) {
                return null;
            }
            $subscriptionPlanId = data_get($subscription, 'stripe_plan_id');
            if (! $subscriptionPlanId) {
                return null;
            }
            $subscriptionInvoicePaid = data_get($subscription, 'stripe_invoice_paid');
            if (! $subscriptionInvoicePaid) {
                return null;
            }
            $subscriptionConfigs = collect(config('subscription'));
            $stripePlanId = null;
            $subscriptionConfigs->map(function ($value, $key) use ($subscriptionPlanId, &$stripePlanId) {
                if ($value === $subscriptionPlanId) {
                    $stripePlanId = $key;
                }
            })->first();
            if ($stripePlanId) {
                return str($stripePlanId)->after('stripe_price_id_')->before('_')->lower();
            }
        }

        return 'zero';
    }
}
