<?php

namespace App\Actions\Subscription;

use App\Actions\Stripe\CreateCheckoutSession;
use App\Exceptions\CheckoutUnavailableException;
use App\Models\Team;
use App\Models\User;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;
use Stripe\Exception\ApiErrorException;

/**
 * Subscribe monthly / Subscribe yearly of the pricing plans (Livewire\Subscription\PricingPlans and
 * Web\Subscription\SubscriptionController::checkout(), which allow only admins of the team): starts a Stripe checkout.
 */
class StartTeamCheckout
{
    use AsAction;

    /**
     * @return array{url: string|null, error: string|null} the checkout URL, or the error for the toast (HTML: it can
     *                                                     link the billing portal)
     */
    public function handle(Team $team, User $user, string $type): array
    {
        if ($team->subscription?->stripe_invoice_paid) {
            return ['url' => null, 'error' => 'Team already has an active subscription.'];
        }

        $priceId = match ($type) {
            'dynamic-monthly' => config('subscription.stripe_price_id_dynamic_monthly'),
            'dynamic-yearly' => config('subscription.stripe_price_id_dynamic_yearly'),
            default => config('subscription.stripe_price_id_dynamic_monthly'),
        };

        if (! $priceId) {
            return ['url' => null, 'error' => 'Price ID not found! Please contact the administrator.'];
        }
        try {
            $session = app(CreateCheckoutSession::class)->execute($team, $user, $priceId);
        } catch (ApiErrorException $exception) {
            report($exception);

            return ['url' => null, 'error' => 'Unable to confirm checkout with Stripe. Please try again shortly.'];
        } catch (CheckoutUnavailableException $exception) {
            $message = $exception->getMessage();
            if ($exception->billingPortalUrl) {
                $message .= ' <a href="'.e($exception->billingPortalUrl).'" target="_blank" rel="noopener noreferrer" class="underline">Open billing portal</a>';
            }

            return ['url' => null, 'error' => $message];
        } catch (RuntimeException $exception) {
            report($exception);

            return ['url' => null, 'error' => 'Unable to start checkout. Please try again shortly.'];
        }

        return ['url' => $session->url, 'error' => null];
    }
}
