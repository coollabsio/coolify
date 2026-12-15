<?php

namespace App\Services\DeployTriggers;

use App\Enums\ApplicationDeploymentStatus;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use Illuminate\Support\Facades\Cache;

/**
 * Pull requests that closed while an evaluation of one of their pushes may still wait in the queue.
 * Their skipped rows keep the closure, so `Deploy anyway` cannot bring the preview back.
 */
final class ClosedPullRequests
{
    public static function markClosed(Application $application, int $pullRequestId): void
    {
        // The marker comes before the scan: a skip that commits after the scan sees the marker (TriggerRecorder::recordSkip()).
        Cache::put(self::key($application->id, $pullRequestId), true, now()->addDay());
        // Counts every close, so a reopen cannot let an evaluation from before the close through.
        Cache::add(self::closuresKey($application->id, $pullRequestId), 0, now()->addDay());
        Cache::increment(self::closuresKey($application->id, $pullRequestId));
        self::flagSkippedRows($application->id, $pullRequestId);
    }

    /**
     * Marks the skipped rows of the pull request as closed.
     */
    public static function flagSkippedRows(int $applicationId, int $pullRequestId): void
    {
        ApplicationDeploymentQueue::query()
            ->where('application_id', $applicationId)
            ->where('pull_request_id', $pullRequestId)
            ->where('status', ApplicationDeploymentStatus::SKIPPED->value)
            ->whereNotNull('trigger_reason')
            ->each(function (ApplicationDeploymentQueue $row): void {
                if (! data_get($row->trigger_reason, 'pull_request_closed')) {
                    $row->forceFill(['trigger_reason' => [...$row->trigger_reason, 'pull_request_closed' => true]])->save();
                }
            });
    }

    public static function clear(int $applicationId, int $pullRequestId): void
    {
        Cache::forget(self::key($applicationId, $pullRequestId));
    }

    public static function isClosed(int $applicationId, int $pullRequestId): bool
    {
        return Cache::has(self::key($applicationId, $pullRequestId));
    }

    /**
     * How often the pull request closed. An evaluation that saw fewer closes belongs to an earlier open period.
     */
    public static function closures(int $applicationId, int $pullRequestId): int
    {
        return (int) Cache::get(self::closuresKey($applicationId, $pullRequestId), 0);
    }

    private static function closuresKey(int $applicationId, int $pullRequestId): string
    {
        return "deploy-triggers:pull-request-closures:{$applicationId}:{$pullRequestId}";
    }

    private static function key(int $applicationId, int $pullRequestId): string
    {
        return "deploy-triggers:pull-request-closed:{$applicationId}:{$pullRequestId}";
    }
}
