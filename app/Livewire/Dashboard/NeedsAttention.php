<?php

namespace App\Livewire\Dashboard;

use App\Actions\Dashboard\LoadAttentionItems;
use Illuminate\Contracts\View\View;
use Livewire\Component;

/**
 * The "Needs attention" list of the Overview tab: the urgent items of every check provider the user can see, most
 * urgent first. This nested component has no actions, so it renders only once, with its page.
 */
class NeedsAttention extends Component
{
    public function render(): View
    {
        return view('livewire.dashboard.needs-attention', ['items' => LoadAttentionItems::run(auth()->user(), currentTeam())]);
    }
}
