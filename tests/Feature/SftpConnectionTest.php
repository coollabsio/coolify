<?php

use App\Support\SftpConnection;
use App\Support\SftpConnectionFailed;
use Illuminate\Support\Facades\File;

/**
 * A stub `ssh` on PATH answers the SFTP handshake, logs the files of the connection directory (its working
 * directory), and then answers the next request with a packet of an invalid length.
 */
beforeEach(function () {
    $this->stubDir = sys_get_temp_dir().'/sftp-connection-stub-'.uniqid();
    File::ensureDirectoryExists($this->stubDir.'/bin');
    $log = $this->stubDir.'/log';
    File::put($this->stubDir.'/bin/ssh', <<<BASH
#!/bin/bash
echo start >> "{$log}"
head -c 9 > /dev/null
printf '\\x00\\x00\\x00\\x05\\x02\\x00\\x00\\x00\\x03'
head -c 14 > /dev/null
ls >> "{$log}"
printf '\\x7f\\xff\\xff\\xff'
BASH);
    chmod($this->stubDir.'/bin/ssh', 0755);

    $this->originalPath = getenv('PATH');
    putenv("PATH={$this->stubDir}/bin:{$this->originalPath}");
});

afterEach(function () {
    putenv("PATH={$this->originalPath}");
    File::deleteDirectory($this->stubDir);
});

function stubSftpConnection(): SftpConnection
{
    return new SftpConnection(
        host: 'backup.example.com',
        address: '192.0.2.10',
        port: 22,
        username: 'backup',
        password: null,
        privateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nkey\n-----END OPENSSH PRIVATE KEY-----",
        pinnedHostKey: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl',
        timeout: 5,
    );
}

it('removes the private key from the disk once ssh is logged in', function () {
    $connection = stubSftpConnection();

    expect(fn () => $connection->stat('x'))->toThrow(SftpConnectionFailed::class);

    $files = array_slice(file($this->stubDir.'/log', FILE_IGNORE_NEW_LINES), 1);
    expect($files)->toContain('known_hosts')
        ->not->toContain('identity')
        ->not->toContain('askpass');
});

it('starts a new connection after a packet with an invalid length', function () {
    $connection = stubSftpConnection();

    expect(fn () => $connection->stat('x'))->toThrow(SftpConnectionFailed::class, 'invalid length')
        ->and(fn () => $connection->stat('x'))->toThrow(SftpConnectionFailed::class, 'invalid length');

    $starts = array_filter(file($this->stubDir.'/log', FILE_IGNORE_NEW_LINES), fn (string $line) => $line === 'start');
    expect($starts)->toHaveCount(2);
});
