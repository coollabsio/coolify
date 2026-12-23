<?php

namespace App\Services\Dashboard;

use App\Models\Team;
use App\Models\User;

/**
 * The tabs of the dashboard for both UIs (Livewire\Dashboard\Tabs and components/dashboard/DashboardTabs.svelte):
 * Overview and one tab per check provider the user can see, with its number of urgent items.
 */
final class DashboardTabs
{
    /**
     * @return list<array{key: string, label: string, route: string, href: string, count: int}>
     */
    public static function for(User $user, Team $team): array
    {
        $checks = app(CheckProviders::class);

        return [
            ['key' => 'overview', 'label' => 'Overview', 'route' => 'dashboard', 'href' => route('dashboard', absolute: false), 'count' => 0],
            ...$checks->visible($user, $team)
                ->map(fn (CheckProvider $provider): array => [
                    'key' => $provider->key(),
                    'label' => $provider->label(),
                    'route' => $provider->route(),
                    'href' => route($provider->route(), absolute: false),
                    'count' => $checks->attention($provider, $team)->count(),
                ])
                ->all(),
        ];
    }
}
