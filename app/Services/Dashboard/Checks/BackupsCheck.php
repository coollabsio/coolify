<?php

namespace App\Services\Dashboard\Checks;

use App\Enums\BackupCoverageStatus;
use App\Models\Team;
use App\Models\User;
use App\Services\Backups\TeamBackups;
use App\Services\Dashboard\AttentionItem;
use App\Services\Dashboard\CheckProvider;
use App\Services\Dashboard\TeamData;
use Illuminate\Support\Collection;

/**
 * The backup state of the databases and storages of the team (TeamBackups). Members limited to some projects see the
 * resources they have access to: TeamBackups loads only those.
 */
final class BackupsCheck implements CheckProvider
{
    public function key(): string
    {
        return 'backups';
    }

    public function label(): string
    {
        return 'Backups';
    }

    public function route(): string
    {
        return 'backups';
    }

    public function visibleTo(User $user, Team $team): bool
    {
        return true;
    }

    /** Data that is not backed up now: failing, overdue, not uploaded to S3, or without a schedule. */
    public function attention(Team $team): Collection
    {
        return app(TeamData::class)->backups($team->id)->rows
            ->filter(fn (array $row): bool => in_array($row['status'], BackupCoverageStatus::needsAttention(), true))
            ->map(fn (array $row): AttentionItem => new AttentionItem(
                key: 'backups-'.$row['key'],
                urgency: $row['status'] === BackupCoverageStatus::Failing ? 1 : 2,
                badgeType: $row['status']->badgeType(),
                badgeLabel: $row['status']->label(),
                title: $row['status']->attentionTitle(),
                subtitle: collect([
                    $row['name'],
                    $row['typeLabel'],
                    $row['server']?->name,
                    $row['lastSuccessAt'] ? 'last backup '.$row['lastSuccessAt']->diffForHumans() : null,
                ])->filter()->implode(' · '),
                url: $row['url'],
                actionLabel: $row['status'] === BackupCoverageStatus::NotCovered ? 'Add schedule' : 'Open',
                resource: $row['resource'],
            ))
            ->values();
    }
}
