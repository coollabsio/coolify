<?php

namespace App\Jobs;

use App\Actions\Server\RebootServer;
use App\Events\ServerPatchCheckFinished;
use App\Models\Server;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldBeEncrypted;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use Illuminate\Queue\SerializesModels;
use Illuminate\Support\Facades\Cache;

/**
 * Waits until a server is back from a reboot (RebootServer), then checks its updates and scans its OS packages again.
 * The server counts as rebooting until this job ends, so the pages do not show the state from before the reboot.
 */
class CheckServerAfterRebootJob implements ShouldBeEncrypted, ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable, SerializesModels;

    public const FIRST_CHECK_SECONDS = 30;

    public const RETRY_DELAY_SECONDS = 20;

    /** Physical servers can need more than 10 minutes to start. */
    public const MAX_WAIT_SECONDS = 1200;

    /** More than the number of retries that fit into MAX_WAIT_SECONDS, so the deadline ends the wait. */
    public $tries = 100;

    public $maxExceptions = 1;

    /** One connection check and one patch check (ServerPatchCheckJob). */
    public $timeout = 700;

    public $deleteWhenMissingModels = true;

    /**
     * @param  string  $bootId  The boot ID from before the reboot. The kernel makes a new one at each start.
     * @param  int  $deadline  Unix time at which the job stops waiting for the server.
     */
    public function __construct(public Server $server, public string $bootId, public int $deadline)
    {
        $this->onQueue(maintenance_queue());
    }

    public function handle(): void
    {
        $server = $this->server->fresh(['settings']);
        if (! $server instanceof Server || ! $this->isCurrentReboot()) {
            return;
        }

        $isBack = ! $server->isTransferredAway() && $this->isBack($server);
        if (! $isBack && ! $server->isTransferredAway() && now()->getTimestamp() < $this->deadline) {
            $this->release(self::RETRY_DELAY_SECONDS);

            return;
        }

        // After the deadline, this saves the error of the server that did not come back.
        (new ServerPatchCheckJob($server, true))->handle();
        if ($isBack && ImageRescanJob::canRunOn($server)) {
            ScanHostPackagesJob::dispatchManual($server);
        }
        $this->finish();
    }

    public function failed(): void
    {
        if ($this->isCurrentReboot()) {
            $this->finish();
        }
    }

    private function isCurrentReboot(): bool
    {
        return Cache::get(RebootServer::rebootingCacheKey($this->server)) === $this->bootId;
    }

    private function finish(): void
    {
        Cache::forget(RebootServer::rebootingCacheKey($this->server));
        ServerPatchCheckFinished::dispatch($this->server->team_id, $this->server->uuid);
    }

    /**
     * The boot ID is read first, because a connection check that fails counts toward the "unreachable" notification.
     */
    private function isBack(Server $server): bool
    {
        // A new connection, because the multiplexed one ended with the reboot.
        $bootId = trim((string) instant_remote_process([RebootServer::BOOT_ID_COMMAND], $server, throwError: false, timeout: 15, disableMultiplexing: true, maxAttempts: 1));
        if ($bootId === '' || $this->bootId === '' || $bootId === $this->bootId) {
            return false;
        }

        // Also waits for Docker, and marks a server as reachable again that a check during the reboot marked as offline.
        (new ServerConnectionCheckJob($server))->handle();

        return (bool) $server->isFunctional();
    }
}
