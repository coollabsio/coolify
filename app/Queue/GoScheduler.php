<?php

namespace App\Queue;

use App\Jobs\ApiTokenExpirationWarningJob;
use App\Jobs\CheckForUpdatesJob;
use App\Jobs\CheckHelperImageJob;
use App\Jobs\CheckMissingDatabaseBackupsJob;
use App\Jobs\CheckMissingVolumeBackupsJob;
use App\Jobs\CleanupInstanceStuffsJob;
use App\Jobs\CleanupOrphanedPreviewContainersJob;
use App\Jobs\PullChangelog;
use App\Jobs\PullTemplatesFromCDN;
use App\Jobs\ReconcileGithubRunnersJob;
use App\Jobs\RegenerateSslCertJob;
use App\Jobs\RevalidateUnusableS3StoragesJob;
use App\Jobs\ServerManagerJob;
use App\Jobs\UpdateCoolifyJob;
use Illuminate\Console\Scheduling\Event;
use Illuminate\Console\Scheduling\Schedule;
use Illuminate\Support\Facades\Cache;

/**
 * The events of the schedule that the Go scheduler starts (backend/internal/scheduler has the same list).
 */
final class GoScheduler
{
    /** Go renews this key every minute and deletes it when it stops. */
    public const HEARTBEAT = 'go-scheduler:heartbeat';

    public const EVENTS = [
        'cleanup:ssh-keys',
        'cleanup:livewire-tmp',
        'cleanup:ssh-mux',
        'cleanup:scheduled-job-occurrences',
        ApiTokenExpirationWarningJob::class,
        CheckMissingDatabaseBackupsJob::class,
        CheckMissingVolumeBackupsJob::class,
        RevalidateUnusableS3StoragesJob::class,
        ReconcileGithubRunnersJob::class,
        CleanupInstanceStuffsJob::class,
        CheckHelperImageJob::class,
        ServerManagerJob::class,
        PullTemplatesFromCDN::class,
        PullChangelog::class,
        CheckForUpdatesJob::class,
        UpdateCoolifyJob::class,
        RegenerateSslCertJob::class,
        CleanupOrphanedPreviewContainersJob::class,
    ];

    /**
     * Skip these events in PHP while the Go scheduler runs. When it stops, PHP starts them again.
     */
    public static function handOver(Schedule $schedule): void
    {
        if (! config('constants.coolify.go_scheduler')) {
            return;
        }

        foreach ($schedule->events() as $event) {
            if (self::owns($event)) {
                $event->skip(fn (): bool => Cache::has(self::HEARTBEAT));
            }
        }
    }

    public static function owns(Event $event): bool
    {
        return in_array($event->description, self::EVENTS, true)
            || preg_match('/ scheduled:dispatch( --type=[a-z-]+)?\z/', (string) $event->command) === 1;
    }
}
