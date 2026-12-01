<?php

namespace App\Support;

use App\Models\BaseModel;
use Illuminate\Support\Facades\Cache;

/**
 * Records a stop that runs, so the resource heading can show how long the containers can still take
 * to shut down before Docker kills them.
 */
class StopProgress
{
    /** Time after the timeout for the removal of the containers and the status update. */
    private const EXTRA_SECONDS = 120;

    /**
     * Records the start of the stop. The first record wins: the page records the click, and the
     * queued stop job then calls this again, which must not move the countdown back.
     * Do not broadcast a status change here: open headings then check the status while the
     * containers still run, and a restart limit can queue the stop again.
     */
    public static function start(BaseModel $resource, int $timeoutSeconds): void
    {
        Cache::add(
            self::key($resource),
            ['started_at' => now()->getTimestamp(), 'timeout' => $timeoutSeconds],
            now()->addSeconds($timeoutSeconds + self::EXTRA_SECONDS)
        );
    }

    public static function finish(BaseModel $resource): void
    {
        Cache::forget(self::key($resource));
    }

    /**
     * @return array{started_at: int, timeout: int}|null
     */
    public static function of(BaseModel $resource): ?array
    {
        $progress = Cache::get(self::key($resource));

        return is_array($progress) ? $progress : null;
    }

    private static function key(BaseModel $resource): string
    {
        return 'stop-progress:'.$resource->getMorphClass().':'.$resource->getKey();
    }
}
