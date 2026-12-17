<?php

namespace App\Actions\Subscription;

use App\Actions\Stripe\UpdateSubscriptionQuantity;
use App\Models\Team;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Update Server Limit of the Subscription page (Livewire\Subscription\Actions::updateQuantity() and
 * Web\Subscription\SubscriptionController, which allow only admins of the team). Password confirmation is skipped on
 * purpose: changing the server limit is a reversible billing adjustment (prorated by Stripe).
 */
class ChangeTeamServerLimit
{
    use AsAction;

    /**
     * @return array{serverLimit: int, quantity: int, toast: array{0: 'success'|'error', 1: string}|null} the server
     *                                                                                                    limit and the input after the request, and the toast
     */
    public function handle(Team $team, int $currentLimit, int $quantity): array
    {
        if ($quantity < UpdateSubscriptionQuantity::MIN_SERVER_LIMIT) {
            return ['serverLimit' => $currentLimit, 'quantity' => UpdateSubscriptionQuantity::MIN_SERVER_LIMIT, 'toast' => ['error', 'Minimum server limit is '.UpdateSubscriptionQuantity::MIN_SERVER_LIMIT.'.']];
        }

        if ($quantity === $currentLimit) {
            return ['serverLimit' => $currentLimit, 'quantity' => $quantity, 'toast' => null];
        }

        $result = (new UpdateSubscriptionQuantity)->execute($team, $quantity);

        if ($result['success']) {
            AuditSubscriptionChange::run($team, 'quantity_updated', [
                'from_server_limit' => $currentLimit,
                'to_server_limit' => $quantity,
            ]);

            return ['serverLimit' => $quantity, 'quantity' => $quantity, 'toast' => ['success', 'Server limit updated to '.$quantity.'.']];
        }

        return ['serverLimit' => $currentLimit, 'quantity' => $currentLimit, 'toast' => ['error', $result['error'] ?? 'Failed to update server limit.']];
    }
}
