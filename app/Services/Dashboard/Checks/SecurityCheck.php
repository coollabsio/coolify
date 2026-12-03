<?php

namespace App\Services\Dashboard\Checks;

use App\Enums\SecurityFindingSeverity;
use App\Models\Team;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Services\Dashboard\AttentionItem;
use App\Services\Dashboard\CheckProvider;
use App\Services\Security\TeamSecurity;
use Illuminate\Support\Collection;

/**
 * The security findings of the team (TeamSecurity). Admin data: only admins and owners with access to the whole team.
 * Images to update now are left to VulnerabilitiesCheck, so they show once and also to members.
 */
final class SecurityCheck implements CheckProvider
{
    public function key(): string
    {
        return 'security';
    }

    public function label(): string
    {
        return 'Security';
    }

    public function route(): string
    {
        return 'security';
    }

    public function visibleTo(User $user, Team $team): bool
    {
        return app(AccessResolver::class)->coversWholeTeam($user, $team->id) && $user->isAdminOfTeam($team->id);
    }

    public function attention(Team $team): Collection
    {
        return TeamSecurity::load($team)->findings
            ->filter(fn (array $finding): bool => in_array($finding['severity'], SecurityFindingSeverity::needsAttention(), true))
            // VulnerabilitiesCheck lists them, also for members.
            ->reject(fn (array $finding): bool => str_starts_with($finding['key'], TeamSecurity::UPDATE_NOW_KEY_PREFIX))
            ->map(fn (array $finding): AttentionItem => new AttentionItem(
                key: 'security-'.$finding['key'],
                urgency: $finding['severity'] === SecurityFindingSeverity::Critical ? 0 : 1,
                badgeType: $finding['severity']->badgeType(),
                badgeLabel: $finding['severity']->label(),
                title: $finding['title'],
                subtitle: collect([$finding['subject'], $finding['detail']])->filter()->implode(' · '),
                url: $finding['actionUrl'],
                actionLabel: $finding['actionLabel'] ?? 'Open',
                icon: 'shield-alert',
            ))
            ->values();
    }
}
