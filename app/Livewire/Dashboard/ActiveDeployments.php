<?php

namespace App\Livewire\Dashboard;

use App\Actions\Dashboard\LoadDashboardDeployments;
use Illuminate\Support\Collection;
use Livewire\Attributes\Computed;
use Livewire\Component;

/**
 * The lists are computed, not public properties: Livewire would restore them with SELECT * on every poll.
 */
class ActiveDeployments extends Component
{
    /**
     * Not dehydrated, so it is loaded once per request and shared by both lists.
     *
     * @var Collection<int, string>|null
     */
    private ?Collection $teamApplicationIds = null;

    /**
     * Polling target. The lists are loaded again on every render.
     */
    public function refreshDeployments(): void {}

    #[Computed]
    public function activeDeployments(): Collection
    {
        return LoadDashboardDeployments::make()->active($this->teamApplicationIds());
    }

    #[Computed]
    public function recentDeployments(): Collection
    {
        return LoadDashboardDeployments::make()->recent($this->teamApplicationIds());
    }

    /**
     * The Application access grant scope also limits the IDs to the applications the current actor can see.
     *
     * @return Collection<int, string>
     */
    private function teamApplicationIds(): Collection
    {
        return $this->teamApplicationIds ??= LoadDashboardDeployments::make()->teamApplicationIds(currentTeam()->id);
    }

    public function render()
    {
        return view('livewire.dashboard.active-deployments');
    }
}
