<?php

namespace App\Livewire\Dashboard;

use App\Actions\Dashboard\LoadDashboard;
use App\Services\Dashboard\AttentionItem;
use App\Services\Dashboard\CheckProviders;
use Illuminate\Contracts\View\View;
use Illuminate\Support\Collection;
use Livewire\Component;

/**
 * The "Needs attention" list of the Overview tab: the urgent items of every check provider the user can see, most
 * urgent first. This nested component has no actions, so it renders only once, with its page.
 */
class NeedsAttention extends Component
{
    public function render(): View
    {
        return view('livewire.dashboard.needs-attention', ['items' => $this->items()]);
    }

    /**
     * @return Collection<int, AttentionItem>
     */
    private function items(): Collection
    {
        return app(CheckProviders::class)->urgent(auth()->user(), currentTeam(), LoadDashboard::ATTENTION_LIMIT);
    }
}
