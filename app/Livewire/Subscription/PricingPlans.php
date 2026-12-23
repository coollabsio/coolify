<?php

namespace App\Livewire\Subscription;

use App\Actions\Subscription\StartTeamCheckout;
use Livewire\Component;

class PricingPlans extends Component
{
    public function subscribeStripe(string $type): mixed
    {
        $team = currentTeam();
        $user = auth()->user();

        if (! $team || ! $user?->isAdminOfTeam($team->id)) {
            abort(403);
        }

        $result = StartTeamCheckout::run($team, $user, $type);
        if ($result['error'] !== null) {
            $this->dispatch('error', $result['error']);

            return null;
        }

        return redirect($result['url'], 303);
    }

    public function render()
    {
        return view('livewire.subscription.pricing-plans');
    }
}
