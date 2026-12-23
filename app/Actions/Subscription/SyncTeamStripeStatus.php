<?php

namespace App\Actions\Subscription;

use App\Actions\Stripe\UpdateSubscriptionQuantity;
use App\Jobs\ServerLimitCheckJob;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\Cache;
use Lorisleiva\Actions\Concerns\AsAction;
use Stripe\StripeClient;

/**
 * The status check of Subscription > Subscribe (Livewire\Subscription\Index::getStripeStatus() and
 * Web\Subscription\SubscriptionController::status(), which allow only admins of the team): reads the subscription of
 * the team at Stripe and stores an active one.
 */
class SyncTeamStripeStatus
{
    use AsAction;

    /**
     * @return array{active: bool, isUnpaid: bool, isCancelled: bool, error: string|null} `active`: the page goes to
     *                                                                                    Subscription
     */
    public function handle(Team $team, User $user): array
    {
        $result = ['active' => false, 'isUnpaid' => false, 'isCancelled' => false, 'error' => null];
        try {
            $subscription = $team->subscription()->first();
            if (! $subscription?->stripe_customer_id) {
                return $result;
            }
            $stripe = app(StripeClient::class);
            $customer = $stripe->customers->retrieve($subscription->stripe_customer_id);
            if ($customer) {
                $subscriptions = $stripe->subscriptions->all(['customer' => $customer->id]);
                $currentTeam = $team->id ?? null;
                if (count($subscriptions->data) > 0 && $currentTeam) {
                    $foundSubscription = collect($subscriptions->data)->firstWhere('metadata.team_id', $currentTeam);
                    if ($foundSubscription) {
                        $status = data_get($foundSubscription, 'status');
                        $subscription->update([
                            'stripe_subscription_id' => $foundSubscription->id,
                        ]);
                        if ($status === 'active') {
                            $subscription->update([
                                'stripe_invoice_paid' => true,
                                'stripe_past_due' => false,
                                'stripe_plan_id' => data_get($foundSubscription, 'items.data.0.price.id'),
                                'stripe_cancel_at_period_end' => data_get($foundSubscription, 'cancel_at_period_end', false),
                            ]);
                            if (str(data_get($foundSubscription, 'items.data.0.price.lookup_key'))->contains('dynamic')) {
                                $quantity = max(
                                    UpdateSubscriptionQuantity::MIN_SERVER_LIMIT,
                                    min((int) data_get($foundSubscription, 'items.data.0.quantity', 2), UpdateSubscriptionQuantity::MAX_SERVER_LIMIT)
                                );
                                $team->update(['custom_server_limit' => $quantity]);
                                ServerLimitCheckJob::dispatch($team);
                            }
                            $team->unsetRelation('subscription');
                            Cache::forget('user:'.$user->id.':team:'.$team->id);

                            $result['active'] = true;

                            return $result;
                        }
                        if ($status === 'unpaid') {
                            $result['isUnpaid'] = true;
                        }
                    }
                }
                if (count($subscriptions->data) === 0) {
                    $result['isCancelled'] = true;
                }
            }
        } catch (\Exception $e) {
            // Log the error
            logger()->error('Stripe API error: '.$e->getMessage());
            // Set a flag to show an error message to the user
            $result['error'] = 'Could not retrieve subscription information. Please try again later.';
        }

        return $result;
    }
}
