<?php

namespace Tests\Support;

use App\Jobs\ApiTokenExpirationWarningJob;
use App\Jobs\CheckForUpdatesJob;
use App\Jobs\CheckHelperImageJob;
use App\Jobs\CheckMissingDatabaseBackupsJob;
use App\Jobs\CheckMissingVolumeBackupsJob;
use App\Jobs\CleanupInstanceStuffsJob;
use App\Jobs\CleanupOrphanedPreviewContainersJob;
use App\Jobs\DeleteExpiredNodeVolumeCopiesJob;
use App\Jobs\InspectNodeClusterNetworksJob;
use App\Jobs\NotifyNodeHealthJob;
use App\Jobs\PullChangelog;
use App\Jobs\PullTemplatesFromCDN;
use App\Jobs\ReconcileGithubRunnersJob;
use App\Jobs\RecoverStaleNodeOperationsJob;
use App\Jobs\RefreshConnectedNodesJob;
use App\Jobs\RegenerateSslCertJob;
use App\Jobs\RemoveClosedNodePreviewsJob;
use App\Jobs\RevalidateUnusableS3StoragesJob;
use App\Jobs\ServerManagerJob;
use App\Jobs\UpdateCoolifyJob;
use Illuminate\Console\Scheduling\Event;
use Illuminate\Support\Str;

/**
 * The events of the schedule that the Go scheduler starts (backend/internal/scheduler has the same list).
 */
final class LaravelGoScheduler
{
    public const EVENTS = [
        'cleanup:ssh-keys',
        'cleanup:livewire-tmp',
        'cleanup:ssh-mux',
        'cleanup:scheduled-job-occurrences',
        'versions:refresh-local',
        ApiTokenExpirationWarningJob::class,
        CheckMissingDatabaseBackupsJob::class,
        CheckMissingVolumeBackupsJob::class,
        RevalidateUnusableS3StoragesJob::class,
        ReconcileGithubRunnersJob::class,
        RefreshConnectedNodesJob::class,
        InspectNodeClusterNetworksJob::class,
        RecoverStaleNodeOperationsJob::class,
        NotifyNodeHealthJob::class,
        DeleteExpiredNodeVolumeCopiesJob::class,
        RemoveClosedNodePreviewsJob::class,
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

    /** Artisan commands with their options. Go has no `horizon:snapshot`. */
    public const COMMANDS = [
        'cleanup:redis --clear-locks',
        'cleanup:stucked-resources',
        'sanctum:prune-expired --hours=1',
        'cleanup:database-import-uploads',
        'uploads:clear',
        'project-config:release-stuck',
        'dns:release-orphaned-records',
        'cleanup:unreachable-servers',
        'cleanup:database --yes',
    ];

    public static function owns(Event $event): bool
    {
        return in_array($event->description, self::EVENTS, true)
            || Str::endsWith((string) $event->command, array_map(fn (string $command): string => " {$command}", self::COMMANDS))
            || preg_match('/ scheduled:dispatch( --type=[a-z-]+)?\z/', (string) $event->command) === 1;
    }
}
