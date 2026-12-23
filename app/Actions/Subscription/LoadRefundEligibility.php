<?php

namespace App\Actions\Subscription;

use App\Actions\Stripe\RefundSubscription;
use App\Models\Team;
use Carbon\Carbon;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The refund eligibility and the next billing date of the Subscription page (Livewire\Subscription\Actions and
 * Web\Subscription\SubscriptionController, which allow only admins of the team).
 */
class LoadRefundEligibility
{
    use AsAction;

    /**
     * @return array{isRefundEligible: bool, refundDaysRemaining: int, refundAlreadyUsed: bool, nextBillingDate: string|null}
     */
    public function handle(Team $team): array
    {
        $result = ['isRefundEligible' => false, 'refundDaysRemaining' => 0, 'refundAlreadyUsed' => false, 'nextBillingDate' => null];
        if (! isCloud() || ! $team->subscription?->stripe_subscription_id) {
            return $result;
        }

        try {
            $result['refundAlreadyUsed'] = $team->subscription?->stripe_refunded_at !== null;
            $eligibility = (new RefundSubscription)->checkEligibility($team);
            $result['isRefundEligible'] = $eligibility['eligible'];
            $result['refundDaysRemaining'] = $eligibility['days_remaining'];

            if ($eligibility['current_period_end']) {
                $result['nextBillingDate'] = Carbon::createFromTimestamp($eligibility['current_period_end'])->format('M j, Y');
            }
        } catch (\Exception $e) {
            \Log::warning('Refund eligibility check failed: '.$e->getMessage());
        }

        return $result;
    }
}
