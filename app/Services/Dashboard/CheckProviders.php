<?php

namespace App\Services\Dashboard;

use App\Models\Team;
use App\Models\User;
use App\Services\Dashboard\Checks\BackupsCheck;
use App\Services\Dashboard\Checks\SecurityCheck;
use App\Services\Dashboard\Checks\UsageCheck;
use App\Services\Dashboard\Checks\VulnerabilitiesCheck;
use Illuminate\Container\Attributes\Scoped;
use Illuminate\Support\Collection;

/**
 * The topics of the dashboard, in tab order. To add a topic, add its provider here and give it a tab page that renders
 * `<livewire:dashboard.tabs>`. Scoped to the request, so the tabs and the "Needs attention" list of one page load each
 * provider's items once.
 */
#[Scoped]
final class CheckProviders
{
    /** @var list<class-string<CheckProvider>> */
    public const PROVIDERS = [
        UsageCheck::class,
        SecurityCheck::class,
        VulnerabilitiesCheck::class,
        BackupsCheck::class,
    ];

    /** @var array<string, Collection<int, AttentionItem>> Keyed by team ID and provider key. */
    private array $attention = [];

    /**
     * @return Collection<int, CheckProvider>
     */
    public function visible(User $user, Team $team): Collection
    {
        return collect(self::PROVIDERS)
            ->map(fn (string $class): CheckProvider => app($class))
            ->filter(fn (CheckProvider $provider): bool => $provider->visibleTo($user, $team))
            ->values();
    }

    /**
     * @return Collection<int, AttentionItem>
     */
    public function attention(CheckProvider $provider, Team $team): Collection
    {
        return $this->attention[$team->id.'.'.$provider->key()] ??= $provider->attention($team);
    }
}
