<?php

namespace App\Livewire\Dashboard;

use App\Services\Dashboard\CheckProvider;
use App\Services\Dashboard\CheckProviders;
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

    /** @var list<array{key: string, label: string, route: string, count: int}> */
    #[Locked]
    public array $tabs = [];

    public function mount(string $active = 'overview'): void
    {
        $this->active = $active;
        $checks = app(CheckProviders::class);
        $team = currentTeam();

        $this->tabs = [
            ['key' => 'overview', 'label' => 'Overview', 'route' => 'dashboard', 'count' => 0],
            ...$checks->visible(auth()->user(), $team)
                ->map(fn (CheckProvider $provider): array => [
                    'key' => $provider->key(),
                    'label' => $provider->label(),
                    'route' => $provider->route(),
                    'count' => $checks->attention($provider, $team)->count(),
                ])
                ->all(),
        ];
    }

    public function render(): View
    {
        return view('livewire.dashboard.tabs');
    }
}
