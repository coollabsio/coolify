<?php

namespace App\Livewire\Dashboard;

use App\Actions\Dashboard\LoadDashboard;
use App\Actions\Node\FetchLatestSentinelRelease;
use App\Models\Node;
use App\Models\Team;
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
        $team = currentTeam();

        return app(CheckProviders::class)->urgent(auth()->user(), $team, LoadDashboard::ATTENTION_LIMIT, $this->sentinelUpgrades($team));
    }

    /**
     * Servers (Node models) whose Sentinel has a newer release, for the users who can upgrade it. No dashboard tab
     * lists them, so they are not a check provider. Least urgent: the server keeps working on the old version.
     *
     * @return Collection<int, AttentionItem>
     */
    private function sentinelUpgrades(Team $team): Collection
    {
        if (! nodesEnabled() || ! auth()->user()->isAdminOfTeam($team->id)) {
            return collect();
        }
        $nodes = Node::query()->where('team_id', $team->id)->where('is_usable', true)->orderBy('name')->get();
        if ($nodes->isEmpty()) {
            return collect();
        }
        $release = FetchLatestSentinelRelease::run();
        $version = FetchLatestSentinelRelease::label(data_get($release, 'version'), data_get($release, 'image'));

        return $nodes
            ->filter(fn (Node $node): bool => $node->needsSentinelUpgrade($release))
            ->map(fn (Node $node): AttentionItem => new AttentionItem(
                key: 'sentinel-upgrade-'.$node->uuid,
                urgency: 2,
                badgeType: 'warning',
                badgeLabel: 'Upgrade available',
                title: 'Sentinel '.$version.' is available',
                subtitle: $node->name,
                url: route('node.sentinel', ['node_uuid' => $node->uuid]),
                actionLabel: 'Upgrade',
                icon: 'shield-star',
            ))
            ->values();
    }
}
