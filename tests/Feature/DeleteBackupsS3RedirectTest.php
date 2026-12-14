<?php

use App\Models\InstanceSettings;
use App\Models\S3Storage;
use App\Rules\SafeWebhookUrl;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0, 'webhook_allowed_internal_hosts' => ['fake-s3.test'], 'webhook_allow_localhost' => true]));
    SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => ['127.0.0.1']);

    $probe = stream_socket_server('tcp://127.0.0.1:0');
    $this->port = (int) substr(strrchr(stream_socket_get_name($probe, false), ':'), 1);
    fclose($probe);

    $this->requestLog = tempnam(sys_get_temp_dir(), 's3-delete-log-');
    $this->server = proc_open(
        [PHP_BINARY, '-S', '127.0.0.1:'.$this->port, dirname(__DIR__).'/Fixtures/storage/s3-delete-router.php'],
        [['pipe', 'r'], ['file', '/dev/null', 'w'], ['file', '/dev/null', 'w']],
        $pipes,
        null,
        ['REQUEST_LOG' => $this->requestLog],
    );
    $probe = curl_init('http://127.0.0.1:'.$this->port.'/');
    curl_setopt_array($probe, [CURLOPT_RETURNTRANSFER => true, CURLOPT_TIMEOUT => 1]);
    for ($attempt = 0; $attempt < 50 && curl_exec($probe) === false; $attempt++) {
        usleep(100_000);
    }
    file_put_contents($this->requestLog, '');

    $this->storage = new S3Storage;
    $this->storage->setRawAttributes([
        'region' => 'us-east-1',
        'bucket' => 'backups',
        'endpoint' => 'http://fake-s3.test:'.$this->port,
        'use_path_style_endpoint' => true,
    ]);
    $this->storage->forceFill(['key' => 'key', 'secret' => 'secret']);
});

afterEach(function () {
    proc_terminate($this->server);
    proc_close($this->server);
    @unlink($this->requestLog);
    SafeWebhookUrl::resolveHostsUsing(null);
});

it('fails a backup delete that the S3 endpoint answers with a redirect', function (int $status) {
    expect(fn () => deleteBackupsS3("backups/status-{$status}.dmp", $this->storage))
        ->toThrow(RuntimeException::class, 'could not be deleted');

    expect(file_get_contents($this->requestLog))
        ->toContain("DELETE /backups/backups/status-{$status}.dmp")
        ->not->toContain('/redirected');
})->with([301, 302, 303, 307, 308]);

it('deletes a backup that the S3 endpoint answers with 204', function () {
    deleteBackupsS3('backups/old.dmp', $this->storage);

    expect(file_get_contents($this->requestLog))->toBe("DELETE /backups/backups/old.dmp\n");
});
