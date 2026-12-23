<?php

namespace App\Livewire\Dashboard;

use App\Services\Dashboard\DashboardTabs;
use Illuminate\Contracts\View\View;
use Livewire\Attributes\Locked;
use Livewire\Component;

/**
 * The tabs of the dashboard: Overview and one tab per check provider the user can see, with its number of urgent
 * items. Counted once in mount(): this nested component does not render again with its page.
 */
class Tabs extends Component
{
    #[Locked]
    public string $active = 'overview';

    /** @var list<array{key: string, label: string, route: string, href: string, count: int}> */
    #[Locked]
    public array $tabs = [];

    public function mount(string $active = 'overview'): void
    {
        $this->active = $active;
        $this->tabs = DashboardTabs::for(auth()->user(), currentTeam());
    }

    public function render(): View
    {
        return view('livewire.dashboard.tabs');
    }
}
