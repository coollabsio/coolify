<?php

namespace App\Actions\Server;

use App\Jobs\CheckServerAfterRebootJob;
use App\Models\Server;
use Illuminate\Support\Facades\Cache;
use Lorisleiva\Actions\Concerns\AsAction;

class RebootServer
{
    use AsAction;

    /**
     * Starts the reboot a few seconds later, so the SSH command returns before the connection drops.
     * It prints the current boot ID, so CheckServerAfterRebootJob can tell when the server started again.
     * systemd-run runs the reboot outside of the SSH session; other systems use a detached `reboot`.
     */
    public const COMMAND = <<<'SH'
sh -c 'if command -v systemd-run >/dev/null 2>&1; then systemd-run --on-active=5 --timer-property=AccuracySec=1s systemctl reboot >/dev/null 2>&1; else nohup sh -c "sleep 5; reboot" >/dev/null 2>&1 </dev/null & fi; echo "REBOOT_SCHEDULED $(cat /proc/sys/kernel/random/boot_id 2>/dev/null)"'
SH;

    public const BOOT_ID_COMMAND = 'cat /proc/sys/kernel/random/boot_id';

    public static function rebootingCacheKey(Server $server): string
    {
        return "server-rebooting:{$server->uuid}";
    }

    /**
     * True from the start of a reboot until the check after the reboot ends (CheckServerAfterRebootJob).
     */
    public static function isRebooting(Server $server): bool
    {
        return Cache::has(self::rebootingCacheKey($server));
    }

    public function handle(Server $server): void
    {
        $server->assertNotTransferredAway();
        if (! $server->isFunctional()) {
            throw new \RuntimeException('Server is not reachable or not ready.');
        }

        $cacheKey = self::rebootingCacheKey($server);
        if (! Cache::add($cacheKey, 'starting', now()->addMinutes(5))) {
            throw new \RuntimeException('The server is already rebooting.');
        }

        try {
            $output = (string) instant_remote_process([self::COMMAND], $server);
            if (preg_match('/REBOOT_SCHEDULED ?([0-9a-f-]*)/', $output, $matches) !== 1) {
                throw new \RuntimeException('The reboot could not be started.');
            }

            $deadline = now()->addSeconds(CheckServerAfterRebootJob::MAX_WAIT_SECONDS);
            // The state outlives the last check, which clears it.
            Cache::put($cacheKey, $matches[1], $deadline->copy()->addMinutes(15));
            CheckServerAfterRebootJob::dispatch($server, $matches[1], $deadline->getTimestamp())
                ->delay(now()->addSeconds(CheckServerAfterRebootJob::FIRST_CHECK_SECONDS));
        } catch (\Throwable $e) {
            Cache::forget($cacheKey);

            throw $e;
        }
    }
}
