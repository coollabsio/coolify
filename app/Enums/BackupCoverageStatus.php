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

    /** The last run of an enabled schedule saved the backup locally, but its upload to S3 failed. */
    case UploadFailing = 'upload_failing';

    /** A database that Coolify can back up has no schedule. */
    case NotCovered = 'not_covered';

    /** Schedules exist, but all are disabled. */
    case Disabled = 'disabled';

    /** Healthy, but no enabled schedule saves to S3. */
    case LocalOnly = 'local_only';

    /** An enabled schedule is not overdue yet, but no enabled schedule has a successful run. */
    case Pending = 'pending';

    case Healthy = 'healthy';

    public function label(): string
    {
        return match ($this) {
            self::Failing => 'Failing',
            self::Stale => 'Overdue',
            self::UploadFailing => 'Upload failed',
            self::NotCovered => 'No backup',
            self::Disabled => 'Disabled',
            self::LocalOnly => 'Local only',
            self::Pending => 'Awaiting first backup',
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
            self::Stale, self::UploadFailing, self::NotCovered => 'warning',
            self::Disabled, self::LocalOnly, self::Pending => 'neutral',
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
            self::UploadFailing => 'The upload of the backup to S3 failed',
            self::NotCovered => 'The database has no backup schedule',
            self::Disabled => 'All backup schedules are disabled',
            self::LocalOnly => 'The backups are not on S3',
            self::Pending => 'The first backup has not run yet',
            self::Healthy => 'The backups work',
        };
    }

    /**
     * The statuses the dashboard lists under "Needs attention": data that is not backed up now, or not to S3 as set.
     *
     * @return list<self>
     */
    public static function needsAttention(): array
    {
        return [self::Failing, self::Stale, self::UploadFailing, self::NotCovered];
    }

    /**
     * The position in the urgency order, 0 first.
     */
    public function order(): int
    {
        return array_search($this, self::cases(), true);
    }
}
