<?php

namespace App\Console;

use App\Actions\Node\CleanupOperations;
use App\Jobs\ApiTokenExpirationWarningJob;
use App\Jobs\AutoUpgradeSentinelJob;
use App\Jobs\CheckClusterMoveForwardsJob;
use App\Jobs\CheckForUpdatesJob;
use App\Jobs\CheckHelperImageJob;
use App\Jobs\CheckMissingDatabaseBackupsJob;
use App\Jobs\CheckMissingVolumeBackupsJob;
use App\Jobs\CleanupInstanceStuffsJob;
use App\Jobs\CleanupLivewireTemporaryUploads;
use App\Jobs\CleanupOrphanedPreviewContainersJob;
use App\Jobs\CleanupStaleMultiplexedConnections;
use App\Jobs\CleanupUnusedSshKeys;
use App\Jobs\DeleteExpiredNodeVolumeCopiesJob;
use App\Jobs\DeployNodeStackJob;
use App\Jobs\DistributeFluxTrustBundleJob;
use App\Jobs\InspectNodeClusterNetworksJob;
use App\Jobs\NotifyNodeHealthJob;
use App\Jobs\ProcessNodeBuildQueueJob;
use App\Jobs\PullChangelog;
use App\Jobs\PullTemplatesFromCDN;
use App\Jobs\PurgeMovedV4ResourcesJob;
use App\Jobs\ReconcileGithubRunnersJob;
use App\Jobs\RecoverStaleNodeOperationsJob;
use App\Jobs\RefreshConnectedNodesJob;
use App\Jobs\RegenerateSslCertJob;
use App\Jobs\RemoveClosedNodePreviewsJob;
use App\Jobs\RenewNodeDatabaseSslCertificatesJob;
use App\Jobs\RevalidateUnusableS3StoragesJob;
use App\Jobs\ScheduledJobManager;
use App\Jobs\ServerManagerJob;
use App\Jobs\UpdateCoolifyJob;
use App\Models\InstanceSettings;
use App\Services\ScheduledJobDeliveryService;
use Cron\CronExpression;
use Illuminate\Console\Scheduling\Schedule;
use Illuminate\Foundation\Console\Kernel as ConsoleKernel;

class Kernel extends ConsoleKernel
{
    private const MAX_CDN_DELAY_SECONDS = 3600;

    private Schedule $scheduleInstance;

    private InstanceSettings $settings;

    private string $updateCheckFrequency;

    private string $instanceTimezone;

    protected function schedule(Schedule $schedule): void
    {
        $this->scheduleInstance = $schedule;
        $this->settings = instanceSettings();
        $this->updateCheckFrequency = $this->settings->update_check_frequency ?: '0 * * * *';

        $this->instanceTimezone = $this->settings->instance_timezone ?: config('app.timezone');

        if (validate_timezone($this->instanceTimezone) === false) {
            $this->instanceTimezone = config('app.timezone');
        }

        // Files are local to each cloud node; do not dispatch to the shared queue.
        $this->scheduleInstance->call(fn () => app(CleanupUnusedSshKeys::class)->handle())
            ->name('cleanup:ssh-keys')
            ->hourly();

        $this->scheduleInstance->call(fn () => app(CleanupLivewireTemporaryUploads::class)->handle())
            ->name('cleanup:livewire-tmp')
            ->everyFifteenMinutes();

        $this->scheduleInstance->call(fn () => app(CleanupStaleMultiplexedConnections::class)->handle())
            ->name('cleanup:ssh-mux')
            ->hourly()
            ->when(fn () => config('constants.ssh.mux_enabled'));
        $this->scheduleInstance->command('flux:renew-certificate')->daily()->onOneServer()->withoutOverlapping(30)
            ->when(fn () => nodesInUse());
        // Retries trust bundle delivery to connected Nodes that missed a CA rotation step.
        $this->scheduleInstance->job(new DistributeFluxTrustBundleJob)
            ->everyFiveMinutes()
            ->onOneServer()
            ->when(fn () => nodesInUse());
        $this->scheduleInstance->call(fn () => CleanupOperations::run())
            ->name('cleanup:node-operations')
            ->daily()
            ->onOneServer()
            ->withoutOverlapping(30);
        $this->scheduleInstance->job(new RefreshConnectedNodesJob)
            ->everyMinute()
            ->onOneServer()
            ->when(fn () => nodesInUse());
        $this->scheduleInstance->job(new NotifyNodeHealthJob)
            ->everyMinute()
            ->onOneServer()
            ->when(fn () => nodesInUse());
        $this->scheduleInstance->job(new RecoverStaleNodeOperationsJob)
            ->everyFiveMinutes()
            ->onOneServer()
            ->when(fn () => nodesInUse());
        // A push stored during a stack deploy whose deferred deploy a dead worker lost.
        $this->scheduleInstance->call(fn () => DeployNodeStackJob::deployPendingCommits())
            ->name('nodes:deploy-pending-stack-commits')
            ->everyFiveMinutes()
            ->onOneServer()
            ->when(fn () => nodesInUse());
        $this->scheduleInstance->job(new ProcessNodeBuildQueueJob)
            ->everyMinute()
            ->onOneServer()
            ->when(fn () => nodesInUse());
        $this->scheduleInstance->job(new DeleteExpiredNodeVolumeCopiesJob)
            ->hourly()
            ->onOneServer()
            ->when(fn () => nodesInUse());
        $this->scheduleInstance->job(new RemoveClosedNodePreviewsJob)
            ->daily()
            ->onOneServer()
            ->when(fn () => nodesInUse());
        // The stopped v4 resources of moves to a cluster, 7 days after the move (decision 0041).
        $this->scheduleInstance->job(new PurgeMovedV4ResourcesJob)
            ->hourly()
            ->onOneServer()
            ->when(fn () => nodesInUse());
        // The forward from the v4 proxy after a move, until DNS points to the cluster (decision 0041).
        $this->scheduleInstance->job(new CheckClusterMoveForwardsJob)
            ->everyTenMinutes()
            ->onOneServer()
            ->when(fn () => nodesInUse());
        // Host Sentinel follows the sentinel-host release of versions.json (the CDN), like the v4 Sentinel.
        $this->scheduleInstance->job(new AutoUpgradeSentinelJob)
            ->hourly()
            ->onOneServer()
            ->when(fn () => nodesInUse());
        $this->scheduleInstance->job(new InspectNodeClusterNetworksJob)
            ->everyMinute()
            ->onOneServer()
            ->withoutOverlapping(10)
            ->when(fn () => nodesInUse());
        // Every cloud node reads its own versions.json, so each node refreshes it (no onOneServer).
        $this->scheduleInstance->call(fn () => refresh_versions_file())
            ->name('versions:refresh-local')
            ->hourly()
            ->when(fn () => isCloud());
        $this->scheduleInstance->command('cleanup:redis --clear-locks')->daily();
        $this->scheduleInstance->call(fn () => app(ScheduledJobDeliveryService::class)->deleteOldOccurrences())
            ->name('cleanup:scheduled-job-occurrences')
            ->dailyAt('04:00')
            ->onOneServer();
        $this->scheduleInstance->command('cleanup:stucked-resources')
            ->dailyAt('03:17')
            ->onOneServer()
            ->withoutOverlapping(60)
            ->runInBackground();
        $this->scheduleInstance->command('sanctum:prune-expired --hours=1')->hourly()->onOneServer();
        $this->scheduleInstance->command('cleanup:database-import-uploads')->hourly()->onOneServer();
        // Deletes upload chunks older than an hour (config/chunk-upload.php), so a more frequent run only starts more PHP processes.
        $this->scheduleInstance->command('uploads:clear')->hourly();
        $this->scheduleInstance->command('project-config:release-stuck')->everyFiveMinutes()->onOneServer();
        $this->scheduleInstance->command('dns:release-orphaned-records')
            ->hourly()
            ->onOneServer()
            ->withoutOverlapping(60)
            ->runInBackground();
        $this->scheduleInstance->job(new ApiTokenExpirationWarningJob)->hourly()->onOneServer();
        $this->scheduleInstance->job(new CheckMissingDatabaseBackupsJob)->hourly()->onOneServer();
        $this->scheduleInstance->job(new CheckMissingVolumeBackupsJob)->hourly()->onOneServer();
        $this->scheduleInstance->job(new RevalidateUnusableS3StoragesJob)->hourly()->onOneServer();
        $this->scheduleInstance->job(new ReconcileGithubRunnersJob)->everyMinute()->onOneServer();

        if (isDev()) {
            // Instance Jobs
            $this->scheduleInstance->command('horizon:snapshot')->everyMinute();
            $this->scheduleInstance->job(new CleanupInstanceStuffsJob)->everyMinute()->onOneServer();
            $this->scheduleInstance->job(new CheckHelperImageJob)->everyTenMinutes()->onOneServer();

            // Server Jobs
            $this->scheduleInstance->job(new ServerManagerJob)->everyMinute()->onOneServer();
        } else {
            // Instance Jobs
            $this->scheduleInstance->command('horizon:snapshot')->everyFiveMinutes();
            $this->scheduleInstance->command('cleanup:unreachable-servers')->daily()->onOneServer();

            $this->scheduleInstance->job($this->withCdnDelay(new PullTemplatesFromCDN, $this->updateCheckFrequency))->cron($this->updateCheckFrequency)->timezone($this->instanceTimezone)->onOneServer();
            $this->scheduleInstance->job($this->withCdnDelay(new PullChangelog, $this->updateCheckFrequency))->cron($this->updateCheckFrequency)->timezone($this->instanceTimezone)->onOneServer();

            $this->scheduleInstance->job(new CleanupInstanceStuffsJob)->everyTwoMinutes()->onOneServer();
            $this->scheduleUpdates();

            // Server Jobs
            $this->scheduleInstance->job(new ServerManagerJob)->everyMinute()->onOneServer();

            $this->scheduleInstance->job(new RegenerateSslCertJob)->twiceDaily()->onOneServer();
            $this->scheduleInstance->job(new RenewNodeDatabaseSslCertificatesJob)->twiceDaily()->onOneServer()->when(fn () => nodesInUse());

            $this->scheduleInstance->command('cleanup:database --yes')->daily();

            // Cleanup orphaned PR preview containers daily
            $this->scheduleInstance->job(new CleanupOrphanedPreviewContainersJob)->daily()->onOneServer();
        }

        // Scheduled Jobs (Backups & Tasks). Last, because in sequential mode the scheduler waits for it.
        $this->scheduleScheduledJobManager();
    }

    /**
     * Run the manager from the scheduler, not from a queue worker. A busy queue could delay it
     * past the catch-up window, and then due backups and tasks would be skipped.
     *
     * Sequential mode runs all schedule types after each other in one process. The scheduler waits for
     * it, because a background command starts one more PHP process (schedule:finish) every minute.
     * schedule:work starts each minute's schedule:run on its own, so a slow run does not delay the next.
     * Concurrent mode runs each type in its own background process with its own overlap lock, so a
     * slow type cannot make another type skip a run, but each process loads the full application
     * every minute (more CPU and memory).
     */
    private function scheduleScheduledJobManager(): void
    {
        $concurrent = $this->scheduledJobsDispatchMode() === 'concurrent';
        $commands = $concurrent
            ? array_map(fn (string $type) => "scheduled:dispatch --type={$type}", array_keys(ScheduledJobManager::TYPES))
            : ['scheduled:dispatch'];

        foreach ($commands as $command) {
            $event = $this->scheduleInstance->command($command)
                ->everyMinute()
                ->onOneServer()
                ->withoutOverlapping(5);

            if ($concurrent) {
                $event->runInBackground();
            }
        }
    }

    /**
     * SCHEDULED_JOBS_DISPATCH_MODE, or the default: sequential on self-hosted, concurrent on Coolify Cloud.
     */
    private function scheduledJobsDispatchMode(): string
    {
        $mode = strtolower(trim((string) config('constants.coolify.scheduled_jobs_dispatch_mode')));

        if (in_array($mode, ['sequential', 'concurrent'], true)) {
            return $mode;
        }

        return isCloud() ? 'concurrent' : 'sequential';
    }

    private function scheduleUpdates(): void
    {
        $this->scheduleInstance->job($this->withCdnDelay(new CheckForUpdatesJob, $this->updateCheckFrequency))
            ->cron($this->updateCheckFrequency)
            ->timezone($this->instanceTimezone)
            ->onOneServer();

        if ($this->settings->is_auto_update_enabled) {
            $autoUpdateFrequency = $this->settings->auto_update_frequency;
            $this->scheduleInstance->job($this->withCdnDelay(new UpdateCoolifyJob, $autoUpdateFrequency))
                ->cron($autoUpdateFrequency)
                ->timezone($this->instanceTimezone)
                ->onOneServer();
        }
    }

    /**
     * All instances share the same default cron, so without a delay they all request the CDN at the
     * same second and Cloudflare rejects the burst (error 1200). Each instance gets a stable offset
     * inside the cron interval (at most one hour), so the requests spread evenly and each instance
     * still runs at a regular interval.
     */
    private function withCdnDelay(object $job, string $cron): object
    {
        return $job->delay(self::cdnDelaySeconds($cron));
    }

    public static function cdnDelaySeconds(string $cron): int
    {
        try {
            $expression = new CronExpression($cron);
            $nextRun = $expression->getNextRunDate();
            $interval = $expression->getNextRunDate($nextRun)->getTimestamp() - $nextRun->getTimestamp();
        } catch (\Throwable) {
            $interval = self::MAX_CDN_DELAY_SECONDS;
        }
        $window = max(1, min($interval, self::MAX_CDN_DELAY_SECONDS));
        $instanceId = (string) (config('app.id') ?: config('app.key'));

        return crc32('cdn-delay:'.$instanceId) % $window;
    }

    protected function commands(): void
    {
        $this->load(__DIR__.'/Commands');

        require base_path('routes/console.php');
    }
}
