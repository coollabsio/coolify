<?php

namespace App\Actions\Server;

use App\Models\Server;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Support\Facades\Cache;
use Lorisleiva\Actions\Concerns\AsAction;

class StopSentinel
{
    use AsAction;

    /**
     * The stop waits for a running start, so a start that began before Sentinel was turned off cannot recreate the container after the stop.
     *
     * @throws LockTimeoutException when a start for the server does not finish in time
     */
    public function handle(Server $server): void
    {
        Cache::lock(StartSentinel::lockKey($server), StartSentinel::LOCK_SECONDS)->block(
            StartSentinel::LOCK_WAIT_SECONDS,
            fn () => self::removeContainer($server),
        );
    }

    /**
     * Only for a caller that holds the start lock of the server.
     */
    public static function removeContainer(Server $server): void
    {
        instant_remote_process(['docker rm -f coolify-sentinel'], $server, false);
        $server->sentinelHeartbeat(isReset: true);
    }
}
