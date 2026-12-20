<?php

namespace App\Services\Dashboard;

use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Collection;

/**
 * A fleet-wide topic of the dashboard (Security, Backups, ...). Each provider has a tab page under `/dashboard`, and
 * reports its urgent items for the "Needs attention" list of the Overview tab. Register a provider in CheckProviders.
 */
interface CheckProvider
{
    /** A unique, stable identifier, for example `security`. */
    public function key(): string;

    /** The tab label. */
    public function label(): string;

    /** The name of the route of the tab page. */
    public function route(): string;

    /** True when the user can open the tab page in the team. */
    public function visibleTo(User $user, Team $team): bool;

    /**
     * Only the items that need action now. Called only when visibleTo() is true.
     *
     * @return Collection<int, AttentionItem>
     */
    public function attention(Team $team): Collection;
}
