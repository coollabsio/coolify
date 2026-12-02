<?php

namespace App\Services\Dashboard\Checks;

use App\Models\Team;
use App\Models\User;
use App\Services\Dashboard\CheckProvider;
use Illuminate\Support\Collection;

/**
 * The image scan results of the resources the user can see. It reports nothing under "Needs attention": images to
 * update now are already findings of SecurityCheck, and the Overview shows its own callout for them.
 */
final class VulnerabilitiesCheck implements CheckProvider
{
    public function key(): string
    {
        return 'vulnerabilities';
    }

    public function label(): string
    {
        return 'Vulnerabilities';
    }

    public function route(): string
    {
        return 'vulnerabilities';
    }

    /** Members limited to some projects see the resources they have access to. */
    public function visibleTo(User $user, Team $team): bool
    {
        return true;
    }

    public function attention(Team $team): Collection
    {
        return collect();
    }
}
