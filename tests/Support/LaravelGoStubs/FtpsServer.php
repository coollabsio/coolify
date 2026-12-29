<?php

namespace Tests\Support\LaravelGoStubs;

use Symfony\Component\Process\Process;

/**
 * Starts ftps-server.php for the OutsideWorld of a test. Both runs use the same port, and the commands are in the SSH
 * transcript. Needs LARAVEL_GO_CERTIFICATE, see scripts/laravel-go-containers.sh.
 */
final class FtpsServer
{
    /** @var array<string, array{Process, int}> */
    private static array $servers = [];

    /**
     * @param  array<string, mixed>  $rules  See ftps-server.php.
     * @param  string|null  $directory  The directory of the OutsideWorld. Without it, the world must be in use in this process.
     * @return int The port on localhost.
     */
    public static function start(array $rules = [], ?string $directory = null): int
    {
        // OutsideWorld puts its directory first.
        $directory ??= explode(':', (string) getenv('PATH'))[0];
        file_put_contents("$directory/ftps.json", json_encode($rules, JSON_THROW_ON_ERROR));
        if (! isset(self::$servers[$directory])) {
            $server = new Process([PHP_BINARY, __DIR__.'/ftps-server.php', "$directory/ftps-port", (string) getenv('LARAVEL_GO_CERTIFICATE'), $directory], timeout: null);
            $server->disableOutput()->start();
            for ($i = 0; $i < 250 && ! is_file("$directory/ftps-port"); $i++) {
                usleep(20_000);
            }
            // Only the server of the current test runs.
            self::$servers = [$directory => [$server, (int) file_get_contents("$directory/ftps-port")]];
        }

        return self::$servers[$directory][1];
    }
}
