<?php

namespace App\Actions\Boarding;

use App\Models\Team;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Skip setup" and the end of the onboarding: the team no longer opens the onboarding. Livewire\Boarding\Index and
 * its Svelte version (Web\Boarding\OnboardingController) use this action.
 */
class FinishBoarding
{
    use AsAction;

    public function handle(Team $team): void
    {
        Team::find($team->id)->update([
            'show_boarding' => false,
        ]);
        refreshSession();
    }
}
