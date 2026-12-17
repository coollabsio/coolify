<?php

namespace App\Actions\Subscription;

use App\Actions\Stripe\RefundSubscription;
use App\Models\Team;
use Lorisleiva\Actions\Concerns\AsAction;
use Stripe\StripeClient;

/**
 * Cancel Immediately of the Subscription page (Livewire\Subscription\Actions and
 * Web\Subscription\SubscriptionController, which allow only admins of the team and check the password first): ends
 * the Stripe subscription now, with a refund of the latest payment when asked.
 */
class CancelTeamSubscriptionNow
{
    use AsAction;

    public function handle(Team $team, bool $refund): bool
    {
        if ($refund) {
            // Eligibility is re-validated server-side inside RefundSubscription::execute()
            $result = app(RefundSubscription::class)->execute($team);

            if ($result['success']) {
                AuditSubscriptionChange::run($team, 'refunded');
            }

            return $result['success'];
        }

        $subscription = $team->subscription;

        if (! $subscription?->stripe_subscription_id) {
            return false;
        }

        // subscriptionEnded() clears the ID on this model, so keep it for the log.
        $subscriptionId = $subscription->stripe_subscription_id;

        try {
            $stripe = app(StripeClient::class);
            $stripe->subscriptions->cancel($subscriptionId);

            $subscription->update([
                'stripe_cancel_at_period_end' => false,
                'stripe_invoice_paid' => false,
                'stripe_trial_already_ended' => false,
                'stripe_past_due' => false,
                'stripe_feedback' => 'Cancelled immediately by user',
                'stripe_comment' => 'Subscription cancelled immediately by user at '.now()->toDateTimeString(),
            ]);

            $team->subscriptionEnded($subscription);

            AuditSubscriptionChange::run($team, 'cancelled', ['cancel_at_period_end' => false]);

            \Log::info("Subscription {$subscriptionId} cancelled immediately for team {$team->name}");

            return true;
        } catch (\Exception $e) {
            \Log::error("Immediate cancellation error for team {$team->id}: ".$e->getMessage());

            return false;
        }
    }
}
