<?php

namespace Tests\Support\LaravelGoStubs;

use App\Services\Dns\DnsResolver;
use RuntimeException;
use Symfony\Component\Process\Process;

/**
 * A DNS server on a spare loopback address. Coolify always asks port 53, so only root can start it.
 */
final class DnsServer
{
    public const ADDRESS = '127.0.0.77';

    private static ?Process $process = null;

    public static function available(): bool
    {
        return posix_geteuid() === 0;
    }

    /** dns-server.php has the answers. */
    public static function start(): void
    {
        if (self::$process?->isRunning()) {
            return;
        }
        self::$process = new Process([PHP_BINARY, '-n', __DIR__.'/dns-server.php', self::ADDRESS], timeout: null);
        self::$process->start();
        register_shutdown_function(fn () => self::$process?->stop(0));
        for ($i = 0; $i < 100; $i++) {
            if ((new DnsResolver(self::ADDRESS, timeout: 1))->query('server.test') !== false) {
                return;
            }
            usleep(50_000);
        }
        throw new RuntimeException('The DNS server did not start: '.self::$process->getErrorOutput());
    }
}
