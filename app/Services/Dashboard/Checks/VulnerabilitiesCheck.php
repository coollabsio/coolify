<?php

namespace App\Services\Dashboard\Checks;

use App\Models\Team;
use App\Models\User;
use App\Services\Dashboard\AttentionItem;
use App\Services\Dashboard\CheckProvider;
use App\Services\Dashboard\TeamData;
use App\Services\ImageScan\TeamVulnerabilities;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;

/**
 * The image scan results of the resources the user can see. Under "Needs attention" it lists the resources with an
 * image to update now: a fixed vulnerability with a known exploit. The resource models hide resources outside the
 * access grants of the user.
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
        return app(TeamData::class)->updateNowResources($team->id)
            ->map(fn (Model $resource): AttentionItem => new AttentionItem(
                key: 'vulnerabilities-'.$resource->getAttribute('uuid'),
                urgency: 1,
                badgeType: 'error',
                badgeLabel: 'Update now',
                title: 'An image needs a security update now',
                subtitle: (string) $resource->getAttribute('name'),
                url: TeamVulnerabilities::vulnerabilitiesUrl($resource),
                actionLabel: 'View',
                resource: $resource,
            ))
            ->values();
    }
}
