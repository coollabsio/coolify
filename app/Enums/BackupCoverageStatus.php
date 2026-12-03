<?php

namespace App\Enums;

/**
 * The backup state of a resource on the team Backups page. The cases are in urgency order: the page sorts by it.
 */
enum BackupCoverageStatus: string
{
    /** The last finished run of an enabled schedule failed. */
    case Failing = 'failing';

    /** An enabled schedule has no successful run since the run before its last scheduled run. */
    case Stale = 'stale';

    /** A database that Coolify can back up has no schedule. */
    case NotCovered = 'not_covered';

    /** Schedules exist, but all are disabled. */
    case Disabled = 'disabled';

    /** Healthy, but no enabled schedule saves to S3. */
    case LocalOnly = 'local_only';

    case Healthy = 'healthy';

    public function label(): string
    {
        return match ($this) {
            self::Failing => 'Failing',
            self::Stale => 'Overdue',
            self::NotCovered => 'No backup',
            self::Disabled => 'Disabled',
            self::LocalOnly => 'Local only',
            self::Healthy => 'Healthy',
        };
    }

    /**
     * The type of the shared status badge.
     *
     * @return 'error'|'warning'|'neutral'|'success'
     */
    public function badgeType(): string
    {
        return match ($this) {
            self::Failing => 'error',
            self::Stale, self::NotCovered => 'warning',
            self::Disabled, self::LocalOnly => 'neutral',
            self::Healthy => 'success',
        };
    }

    /**
     * The problem as a sentence, for the "Needs attention" list of the dashboard.
     */
    public function attentionTitle(): string
    {
        return match ($this) {
            self::Failing => 'The last backup failed',
            self::Stale => 'The backup is overdue',
            self::NotCovered => 'The database has no backup schedule',
            self::Disabled => 'All backup schedules are disabled',
            self::LocalOnly => 'The backups are not on S3',
            self::Healthy => 'The backups work',
        };
    }

    /**
     * The statuses the dashboard lists under "Needs attention": data that is not backed up now.
     *
     * @return list<self>
     */
    public static function needsAttention(): array
    {
        return [self::Failing, self::Stale, self::NotCovered];
    }

    /**
     * The position in the urgency order, 0 first.
     */
    public function order(): int
    {
        return array_search($this, self::cases(), true);
    }
}
