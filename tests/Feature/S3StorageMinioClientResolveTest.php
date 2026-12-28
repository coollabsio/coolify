<?php

use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], [
        'webhook_allowed_internal_hosts' => ['localhost'],
        'webhook_allow_localhost' => true,
    ]));
});

afterEach(function () {
    Server::flushIdentityMap();
});

/**
 * @return array{0: Server, 1: S3Storage}
 */
function minioResolveTestSetup(string $endpoint, string $sshUser = 'root'): array
{
    $team = Team::factory()->create();
    $server = Server::factory()->create([
        'team_id' => $team->id,
        'user' => $sshUser,
        'ip' => '203.0.113.10',
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id,
    ]);
    $storage = S3Storage::create([
        'name' => 'Destination',
        'region' => 'us-east-1',
        'key' => 'key',
        'secret' => 'secret',
        'bucket' => 'bucket',
        'endpoint' => $endpoint,
        'team_id' => $team->id,
        'is_usable' => true,
    ]);

    return [$server, $storage];
}

/**
 * The whole SSH command batch of the probe for http://localhost:9000. $dockerRun is the part before the image.
 */
function minioResolveProbeBatch(string $dockerRun): string
{
    $script = <<<'BASH'
        for attempt in {1..3}; do for ip in '127.0.0.1' '::1'; do if timeout 5 bash -c "exec 3<>/dev/tcp/$ip/9000" 2>/dev/null; then echo "$ip"; exit 0; fi; done; if [ -n "$HTTP_PROXY$HTTPS_PROXY$http_proxy$https_proxy" ]; then exit 0; fi; sleep 5; done; echo unreachable
        BASH;

    return "{$dockerRun} 'helper:1.0.0' bash -c ".escapeshellarg($script)."\n";
}

it('pins the IPv6 address of a dual-stack S3 host when only IPv6 connects from the upload network', function () {
    [$server, $storage] = minioResolveTestSetup('http://localhost:9000');
    fakeRemoteProcesses(['*/dev/tcp/*' => '::1', '*' => '']);

    $options = $storage->minioClientResolveOptions($server, 'helper:1.0.0', 'coolify');

    expect($options)->toBe(" --resolve 'localhost:9000=::1'");
    Process::assertRan(fn ($process) => $process->input === minioResolveProbeBatch("docker run --rm --network 'coolify'"));
});

it('pins the IPv4 address when it connects or when the probe gives no result', function (string $probeOutput) {
    [$server, $storage] = minioResolveTestSetup('http://localhost:9000');
    fakeRemoteProcesses(['*/dev/tcp/*' => $probeOutput, '*' => '']);

    expect($storage->minioClientResolveOptions($server, 'helper:1.0.0'))->toBe(" --resolve 'localhost:9000=127.0.0.1'");
})->with([
    'IPv4 connects' => '127.0.0.1',
    'no result, for example behind an HTTP proxy' => '',
    'unexpected output' => '10.0.0.1',
]);

it('runs the probe with sudo on servers with a non-root SSH user', function () {
    [$server, $storage] = minioResolveTestSetup('http://localhost:9000', 'deploy');
    fakeRemoteProcesses(['*/dev/tcp/*' => '::1', '*' => '']);

    expect($storage->minioClientResolveOptions($server, 'helper:1.0.0'))->toBe(" --resolve 'localhost:9000=::1'");
    Process::assertRan(fn ($process) => $process->input === minioResolveProbeBatch('sudo docker run --rm'));
});

it('fails with the address when the server cannot connect to the S3 storage', function (string $endpoint, string $address) {
    [$server, $storage] = minioResolveTestSetup($endpoint);
    fakeRemoteProcesses(['*/dev/tcp/*' => 'unreachable', '*' => '']);

    expect(fn () => $storage->minioClientResolveOptions($server, 'helper:1.0.0'))
        ->toThrow(RuntimeException::class, "The server cannot connect to the S3 storage at {$address}.");
})->with([
    'host name' => ['http://localhost:9000', 'localhost:9000'],
    'IP address with the default port' => ['https://8.8.8.8', '8.8.8.8:443'],
]);

it('checks but does not pin an S3 endpoint that is an IP address', function () {
    [$server, $storage] = minioResolveTestSetup('https://8.8.8.8');
    fakeRemoteProcesses(['*/dev/tcp/*' => '8.8.8.8', '*' => '']);

    expect($storage->minioClientResolveOptions($server, 'helper:1.0.0'))->toBe('');
});
