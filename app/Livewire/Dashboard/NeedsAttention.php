<?php

namespace App\Livewire\Dashboard;

use App\Services\Dashboard\AttentionItem;
use App\Services\Dashboard\CheckProvider;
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
    public const ITEM_LIMIT = 8;

    public function render(): View
    {
        return view('livewire.dashboard.needs-attention', ['items' => $this->items()]);
    }

    /**
     * @return Collection<int, AttentionItem>
     */
    private function items(): Collection
    {
        $checks = app(CheckProviders::class);
        $team = currentTeam();

        return $checks->visible(auth()->user(), $team)
            ->flatMap(fn (CheckProvider $provider): Collection => $checks->attention($provider, $team))
            ->sort(fn (AttentionItem $a, AttentionItem $b): int => ($a->urgency <=> $b->urgency)
                ?: (self::badgeRank($a) <=> self::badgeRank($b))
                ?: strnatcasecmp($a->title, $b->title))
            ->take(self::ITEM_LIMIT)
            ->values();
    }

    /**
     * Red badges before yellow ones at the same urgency.
     */
    private static function badgeRank(AttentionItem $item): int
    {
        return match ($item->badgeType) {
            'error' => 0,
            'warning' => 1,
            default => 2,
        };
    }
}
