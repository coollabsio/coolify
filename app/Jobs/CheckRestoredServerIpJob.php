<?php

namespace App\Jobs;

use App\Models\Server;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldBeEncrypted;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use Illuminate\Queue\SerializesModels;

/**
 * Checks a server whose previous IP was restored automatically. The address may belong to another host by now,
 * so a failed check tells the user to enter the current IP.
 */
class CheckRestoredServerIpJob implements ShouldBeEncrypted, ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable, SerializesModels;

    public $tries = 1;

    public $timeout = 120;

    public const FAILED_HINT = 'Coolify restored the previous IP address of this server when the subscription was paid again, but cannot connect to it. If the server has a new IP address, enter it and validate again.';

    public function __construct(public Server $server) {}

    public function handle(): void
    {
        // The check also resets unreachable_count, so the cleanup does not replace a working IP again.
        ServerConnectionCheckJob::dispatchSync($this->server);
        $this->server->refresh();
        // The check does not connect to a disabled server, so its state says nothing about the IP.
        if ($this->server->settings->force_disabled) {
            return;
        }
        if (! $this->server->settings->is_reachable || $this->server->unreachable_count > 0) {
            $this->server->update(['validation_logs' => self::FAILED_HINT]);
        }
    }
}
