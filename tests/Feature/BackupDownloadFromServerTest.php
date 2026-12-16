<?php

use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Exceptions;
use Illuminate\Support\Facades\File;
use Illuminate\Support\Facades\Storage;
use Symfony\Component\HttpFoundation\File\Exception\FileNotFoundException;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * These tests run the real generated commands. A stub `ssh` on PATH runs the remote command locally,
 * and a stub `sudo` records that it ran.
 */
uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('constants.ssh.mux_enabled', false);
    // The stub ssh cannot answer the host key scan.
    config()->set('constants.ssh.host_key_checking', 'off');
    config()->set('constants.ssh.max_retries', 1);
    Server::flushIdentityMap();

    $this->stubDir = sys_get_temp_dir().'/backup-download-stub-'.uniqid();
    File::ensureDirectoryExists($this->stubDir.'/bin');
    File::put($this->stubDir.'/bin/ssh', "#!/bin/bash\nexec sh -c \"\${@: -1}\"\n");
    File::put($this->stubDir.'/bin/sudo', "#!/bin/sh\ntouch {$this->stubDir}/sudo-used\nexec \"\$@\"\n");
    chmod($this->stubDir.'/bin/ssh', 0755);
    chmod($this->stubDir.'/bin/sudo', 0755);
    $this->backupFile = $this->stubDir.'/archive.tar.gz';
    File::put($this->backupFile, 'backup contents');

    $this->originalPath = getenv('PATH');
    $path = $this->stubDir.'/bin:'.$this->originalPath;
    putenv("PATH={$path}");
    $_SERVER['PATH'] = $_ENV['PATH'] = $path;
});

afterEach(function () {
    putenv("PATH={$this->originalPath}");
    $_SERVER['PATH'] = $_ENV['PATH'] = $this->originalPath;
    File::deleteDirectory($this->stubDir);
    Server::flushIdentityMap();
});

function backupDownloadServer(string $user = 'root'): Server
{
    $team = User::factory()->create()->teams()->first();

    Storage::fake('ssh-keys');
    $privateKey = PrivateKey::factory()->create(['team_id' => $team->id]);
    Storage::disk('ssh-keys')->put("ssh_key@{$privateKey->uuid}", $privateKey->private_key);

    return Server::factory()->create(['team_id' => $team->id, 'private_key_id' => $privateKey->id, 'user' => $user]);
}

function downloadedBackup(StreamedResponse $response): string
{
    ob_start();
    ob_start();
    $response->sendContent();

    return (string) ob_get_clean();
}

it('streams a backup file from the server with the requested content type', function () {
    $response = streamBackupFromServer(backupDownloadServer(), $this->backupFile, 'application/gzip');

    expect($response->headers->get('content-type'))->toBe('application/gzip')
        ->and($response->headers->get('content-disposition'))->toBe('attachment; filename="archive.tar.gz"')
        ->and($response->headers->get('content-length'))->toBe('15')
        ->and(downloadedBackup($response))->toBe('backup contents')
        ->and(file_exists($this->stubDir.'/sudo-used'))->toBeFalse();
});

it('reads the backup file with sudo for a non-root user', function () {
    $response = streamBackupFromServer(backupDownloadServer('ubuntu'), $this->backupFile, 'application/gzip');

    expect(downloadedBackup($response))->toBe('backup contents')
        ->and(file_exists($this->stubDir.'/sudo-used'))->toBeTrue();
});

it('reports a download that fails after part of the file and sends no more than that part', function () {
    Exceptions::fake();
    $response = streamBackupFromServer(backupDownloadServer(), $this->backupFile, 'application/gzip');
    // The connection drops after the first bytes of the file.
    File::put($this->stubDir.'/bin/ssh', "#!/bin/bash\nprintf back; echo 'connection lost' >&2; exit 255\n");

    expect(downloadedBackup($response))->toBe('back')
        ->and($response->headers->get('content-length'))->toBe('15');
    Exceptions::assertReported(fn (RuntimeException $e) => str_contains($e->getMessage(), 'after 4 of 15 bytes (exit code 255): connection lost'));
});

it('throws when the backup file does not exist on the server', function () {
    streamBackupFromServer(backupDownloadServer(), $this->stubDir.'/missing.tar.gz', 'application/gzip');
})->throws(FileNotFoundException::class);

it('refuses a private key from another team', function () {
    $server = backupDownloadServer();
    $server->privateKey->forceFill(['team_id' => $server->team_id + 1]);

    streamBackupFromServer($server, $this->backupFile, 'application/gzip');
})->throws(RuntimeException::class, 'Private key not found for this server.');
