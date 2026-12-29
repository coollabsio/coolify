<?php

use App\Actions\CoolifyTask\RunRemoteProcess;
use App\Helpers\SshMultiplexingHelper;
use App\Jobs\CleanupStaleMultiplexedConnections;
use App\Jobs\CleanupUnusedSshKeys;
use App\Jobs\RotatePrivateKeyJob;
use App\Jobs\ServerConnectionCheckJob;
use App\Models\Application;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\Team;
use App\Rules\SafeWebhookUrl;
use App\Services\Security\SensitiveDataRedactor;
use GuzzleHttp\Exception\TooManyRedirectsException;
use Illuminate\Http\Client\RequestException;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Redis;
use Symfony\Component\Yaml\Yaml;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoStubs\OutsideWorld;

// scripts/test-laravel-go-remote builds the probe and starts PostgreSQL and Redis. The probe calls the Go packages
// internal/remote and internal/outbound, and each case compares them with the PHP helper of the same name.

function outsideProbe(array $operations, array $environment = []): array
{
    $result = Process::timeout(120)->env($environment + ['DATABASE_URL' => '', 'HTTP_PROXY' => ''])
        ->input(json_encode($operations, JSON_THROW_ON_ERROR | JSON_PRESERVE_ZERO_FRACTION))->run([getenv('LARAVEL_GO_PROBE')]);
    // The log of the process holds the lines that PHP writes to its log.
    $errors = preg_replace('~^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d (INFO|WARN|ERROR) .*\R~m', '', $result->errorOutput());
    expect($errors)->toBe('')->and($result->successful())->toBeTrue();

    return array_map(outsideSorted(...), json_decode($result->output(), true, flags: JSON_THROW_ON_ERROR));
}

function outsideSorted(mixed $value): mixed
{
    if (is_array($value)) {
        $value = array_map(outsideSorted(...), $value);
        array_is_list($value) || ksort($value);
    }

    return $value;
}

/** The value or the error of a PHP call, in the form that the probe returns. */
function outsideResult(Closure $call): array
{
    try {
        return ['value' => outsideSorted($call())];
    } catch (Throwable $error) {
        return array_filter(['code' => $error->getCode(), 'error' => $error->getMessage(), 'value' => null], fn (mixed $value, string $key) => $key === 'value' || $value, ARRAY_FILTER_USE_BOTH);
    }
}

/**
 * The address that a target of Go connects to, in the form of SafeWebhookUrl::pinnedAddress() or ::httpClientOptions().
 *
 * @param  array{host: string, port: int, ips: list<string>}  $target
 */
function outsidePin(array $target, bool $address): string
{
    $isIpv6 = fn (string $ip): bool => str_contains($ip, ':');
    if ($address) {
        return collect($target['ips'])->reject($isIpv6)->first() ?? $target['ips'][0] ?? $target['host'];
    }

    return $target['ips'] === [] ? 'not pinned'
        : "{$target['host']}:{$target['port']}:".implode(',', array_map(fn (string $ip): string => $isIpv6($ip) ? "[$ip]" : $ip, $target['ips']));
}

function outsideDatabase(callable $seed): string
{
    $seeded = LaravelGoDatabases::clone(LaravelGoDatabases::template());
    LaravelGoDatabases::use($seeded);
    $seed();

    return $seeded;
}

/** Runs the operations in PHP and in Go on equal databases, and compares results, transcripts and rows. */
function outsideCompare(OutsideWorld $world, string $seeded, array $operations, Closure $php, array $environment = [], ?Closure $state = null, ?Closure $normalize = null): array
{
    $runs = [];
    foreach (['php', 'go'] as $runtime) {
        $database = LaravelGoDatabases::clone($seeded);
        LaravelGoDatabases::use($database);
        $world->reset();
        Cache::flush();
        Redis::connection('default')->flushdb();
        Redis::connection('cache')->flushdb();
        $results = $runtime === 'php'
            ? array_map(fn (array $operation) => outsideResult(fn () => $php($operation)), $operations)
            : outsideProbe($operations, $environment + $world->goEnvironment() + [
                'APP_KEY' => config('app.key'),
                'DATABASE_URL' => LaravelGoDatabases::url($database),
                'REDIS_PREFIX' => config('database.redis.options.prefix'),
                'CACHE_PREFIX' => config('cache.prefix'),
            ]);
        $runs[$runtime] = ['results' => $results, 'transcript' => $normalize ? $normalize($world->transcript()) : $world->transcript(), 'state' => $state ? $state() : null];
        DB::purge('pgsql');
        LaravelGoDatabases::drop($database);
    }
    LaravelGoDatabases::drop($seeded);
    foreach ($operations as $index => $operation) {
        expect($runs['go']['results'][$index])->toBe($runs['php']['results'][$index], json_encode($operation));
    }
    expect($runs['go']['transcript'])->toBe($runs['php']['transcript'])
        ->and($runs['go']['state'])->toBe($runs['php']['state']);

    return $runs['go'];
}

function outsideServers(): void
{
    InstanceSettings::forceCreate(['id' => 0]);
    Team::factory()->create(['id' => 0]);
    $key = PrivateKey::factory()->create(['team_id' => 0, 'uuid' => 'keyuuid']);
    $server = fn (int $id, array $attributes, array $settings = []) => tap(Server::factory()->create([
        'id' => $id, 'uuid' => "server$id", 'name' => "Server $id", 'team_id' => 0, 'private_key_id' => $key->id, 'user' => 'root', 'port' => 22, ...$attributes,
    ]), fn (Server $server) => $server->settings->forceFill($settings)->save());
    $server(0, ['ip' => '10.0.0.1']);
    $server(1, ['ip' => '10.0.0.2', 'user' => 'deploy', 'port' => 2222]);
    $server(2, ['ip' => '2a01:4f8::1', 'user' => 'ubuntu'], ['connection_timeout' => 25, 'is_usable' => true]);
    $server(3, ['ip' => 'tunnel.example.com'], ['is_cloudflare_tunnel' => true]);
    $server(4, ['ip' => '10.0.0.5'], ['force_disabled' => true]);
    $server(5, ['ip' => '10.0.0.6'], ['is_ssh_host_key_check_enforced' => true]);
    $server(6, ['ip' => '10.0.0.7'], ['is_ssh_host_key_check_disabled' => true]);
    $server(7, ['ip' => '10.0.0.8', 'unreachable_count' => 2]);
    $server(8, ['ip' => '10.0.0.9']);
    Server::whereKey(8)->update(['private_key_id' => 999]);
    $server(9, ['ip' => '10.0.0.10']);
    Server::whereKey(9)->update(['user' => '-oProxyCommand=x']);
    $server(10, ['ip' => '10.0.0.11', 'server_metadata' => ['transfer' => ['status' => 'transferred']]], ['force_disabled' => true]);
    $server(11, ['ip' => '10.0.0.12', 'server_metadata' => ['transfer' => ['status' => 'exported']]]);
}

function outsidePhp(array $operation): mixed
{
    $server = Server::findOrFail($operation['server']);
    $opts = (array) ($operation['opts'] ?? []);
    $throw = ! ($opts['ignoreErrors'] ?? false);

    return match ($operation['op']) {
        'run' => ($opts['short'] ?? false)
            ? instant_remote_process_with_timeout($operation['commands'], $server, $throw, $opts['noSudo'] ?? false)
            : instant_remote_process($operation['commands'], $server, $throw, $opts['noSudo'] ?? false, $opts['timeout'] ?? null, $opts['disableMultiplexing'] ?? false, $opts['maxAttempts'] ?? null),
        'write' => instant_remote_write_file($server, $operation['path'], $operation['content'], $throw),
        'upload' => instant_scp($operation['path'], $operation['to'], $server, $throw),
        'download' => instant_scp_from_server($operation['path'], $operation['to'], $server, $throw),
        'probe' => array_map(strval(...), array_values(SshMultiplexingHelper::probeConnection($server))),
        'assert managed here' => $server->assertNotTransferredAway(),
        'stop master' => SshMultiplexingHelper::removeMuxFile($server),
    };
}

beforeEach(function () {
    if (! getenv('LARAVEL_GO_PROBE')) {
        $this->markTestSkipped('Run this through scripts/test-laravel-go-remote.');
    }
    config(['constants.coolify.self_hosted' => true, 'app.url' => 'http://localhost']);
});

it('adds sudo to the same places as PHP', function () {
    $inputs = json_decode(file_get_contents(base_path('tests/Fixtures/laravel-go/sudo-inputs.json')), true, flags: JSON_THROW_ON_ERROR);
    $batches = [];
    foreach (glob(base_path('tests/Fixtures/golden/*/expected/*.yaml')) as $file) {
        foreach (Yaml::parseFile($file)['calls'] as $call) {
            foreach (array_filter([$call['script'] ?? null, $call['command'] ?? null]) as $script) {
                $batches[] = explode("\n", $script);
                $batches[] = [$script];
                // The scripts of non-root servers have sudo already. Without it, they are the input of the parser.
                $batches[] = explode("\n", preg_replace('/\bsudo /', '', $script));
            }
        }
    }
    expect(count($batches))->toBeGreaterThan(500);
    $lines = array_values(array_unique([...$inputs, ...array_merge(...$batches)]));
    $server = new Server(['user' => 'deploy']);

    [$go] = outsideProbe([['op' => 'sudo lines', 'commands' => $lines, 'user' => 'deploy']]);
    $php = parseCommandsByLineForSudo(collect($lines), $server);
    foreach ($lines as $index => $line) {
        expect($go['value'][$index])->toBe($php[$index], $line);
    }
    foreach (array_chunk($lines, 200) as $chunk) {
        foreach (outsideProbe(array_map(fn (string $line) => ['op' => 'sudo line', 'command' => $line, 'user' => 'deploy'], $chunk)) as $index => $result) {
            expect($result['value'])->toBe(parseLineForSudo($chunk[$index], $server), $chunk[$index]);
        }
    }
});

it('hides the same secrets in logs as PHP', function () {
    $texts = json_decode(file_get_contents(base_path('tests/Fixtures/laravel-go/redact-inputs.json')), true, flags: JSON_THROW_ON_ERROR);
    $known = ['supersecretvalue', 'a/b c+d"ü😀x', 'short', '        '];
    $locked = ['ab', 'p.w', 'lockedlong-value', 'é1'];
    $operations = array_map(fn (string $text) => ['op' => 'redact', 'content' => $text, 'known' => $known, 'locked' => $locked], $texts);
    foreach (outsideProbe($operations) as $index => $result) {
        expect($result['value'])->toBe(app(SensitiveDataRedactor::class)->redactText($texts[$index], $known, $locked), $texts[$index]);
    }

    // Random bytes and pieces of UTF-8, with a fixed seed.
    mt_srand(7);
    $bytes = array_map(fn () => implode('', array_map(fn () => ['a', "\xC3", "\xA9", "\xE2\x82", "\xAC", "\xF0\x9F", "\x98\x80", "\xED\xA0\x80", "\xFF", "\xC0\x80", "\xF4\x90", "\xE0\x9F", 'é'][mt_rand(0, 12)], range(1, mt_rand(1, 8)))), range(1, 400));
    $bytes = [...$bytes, '0', '', "0\n"];
    foreach (outsideProbe(array_map(fn (string $text) => ['op' => 'utf8', 'content' => base64_encode($text)], $bytes)) as $index => $result) {
        expect($result['value'])->toBe(sanitize_utf8_text($bytes[$index]), bin2hex($bytes[$index]));
    }

    $begin = '-----BEGIN OPENSSH PRIVATE KEY-----';
    $end = '-----END OPENSSH PRIVATE KEY-----';
    $streams = [["a\nb", "c\nd"], ["x\n$begin\nabc\n", "def\n$end\ny\n", 'z'], ["x\n$begin\nabc\n", 'def'], ["\r50%", "\r100%\n"], ['', 'x']];
    foreach (outsideProbe(array_map(fn (array $chunks) => ['op' => 'complete output', 'chunks' => $chunks], $streams)) as $index => $result) {
        $pending = '';
        $taken = [];
        foreach ($streams[$index] as $position => $chunk) {
            $pending .= $chunk;
            $taken[] = RunRemoteProcess::takeCompleteOutput($pending, $position === count($streams[$index]) - 1);
        }
        expect($result['value'])->toBe($taken);
    }
});

it('sends the same SSH and SCP calls as PHP', function (bool $mux) {
    $world = OutsideWorld::start(ssh: [
        ['match' => 'say null', 'stdout' => "null\n"],
        ['match' => 'say zero', 'stdout' => "0\n"],
        ['match' => 'invalid bytes', 'stdout' => "  é ok \n"],
        ['match' => 'remote failure', 'stderr' => "dial tcp: Connection refused\n", 'exit_code' => 1],
        ['match' => 'silent failure', 'exit_code' => 3],
        ['match' => 'once lost', 'sequence' => [['stderr' => 'ssh: connect to host 10.0.0.1 port 22: Connection timed out', 'exit_code' => 255], ['stdout' => 'back']]],
        ['match' => 'always lost', 'exit_code' => 255],
        ['match' => 'refused handshake', 'stderr' => 'kex_exchange_identification: read: Connection reset by peer', 'exit_code' => 255],
        ['match' => 'wrong login', 'stderr' => 'deploy@10.0.0.2: Permission denied (publickey).', 'exit_code' => 255],
        ['match' => 'changed key', 'stderr' => "@@@@@@@@@@@\n@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\n@@@@@@@@@@@\nIT IS POSSIBLE\nOffending ED25519 key in /x/known_hosts_server0_abc:1\n  remove with:\n  ssh-keygen -f x\nPassword authentication is disabled to avoid man-in-the-middle attacks.\nreal error\n", 'exit_code' => 5],
        ['match' => 'refused key', 'stderr' => "Host key for coolify-server0 has changed.\nHost key verification failed.\n", 'exit_code' => 255],
        ['match' => '/missing', 'stderr' => 'scp: /missing: No such file or directory', 'exit_code' => 1],
    ], mux: $mux);
    try {
        $world->usePhp();
        Queue::fake();
        $download = $world->directory.'/downloaded';
        $run = fn (int $server, array|string $commands, array $opts = []) => ['op' => 'run', 'server' => $server, 'commands' => (array) $commands, 'opts' => (object) $opts];
        $operations = [
            $run(0, ['docker ps', "echo 'it''s' | tee /x"]), $run(0, 'docker ps'),
            $run(0, 'say null'), $run(0, 'say zero'), $run(0, 'invalid bytes'), $run(0, []),
            $run(1, ['mkdir -p /data/coolify/x', 'docker ps | grep a']), $run(1, 'docker ps', ['noSudo' => true]),
            $run(2, 'docker ps', ['timeout' => 7]), $run(3, 'docker ps', ['disableMultiplexing' => true]), $run(3, 'docker ps'),
            $run(4, 'docker ps'), $run(4, 'docker ps', ['ignoreErrors' => true]),
            $run(5, 'docker ps'), $run(6, 'docker ps'), $run(7, 'docker ps'), $run(8, 'docker ps'), $run(9, 'docker ps'),
            $run(0, 'docker ps', ['short' => true]),
            $run(0, 'remote failure'), $run(0, 'silent failure'), $run(0, 'silent failure', ['ignoreErrors' => true]),
            $run(0, 'once lost'), $run(0, 'always lost'), $run(0, 'always lost', ['maxAttempts' => 1]), $run(0, 'always lost', ['ignoreErrors' => true]),
            $run(0, 'refused handshake'), $run(0, 'refused handshake', ['maxAttempts' => 2]), $run(1, 'wrong login'),
            $run(0, 'changed key'), $run(0, 'refused key'),
            ['op' => 'write', 'server' => 0, 'path' => "/data/it's", 'content' => "a\n\$b `c`"], ['op' => 'write', 'server' => 1, 'path' => '/data/x', 'content' => ''],
            ['op' => 'upload', 'server' => 0, 'path' => '/tmp/a b', 'to' => '/data/x'], ['op' => 'upload', 'server' => 2, 'path' => '/tmp/a', 'to' => '/data/x'],
            ['op' => 'upload', 'server' => 3, 'path' => '/tmp/a', 'to' => '/missing'], ['op' => 'upload', 'server' => 3, 'path' => '/tmp/a', 'to' => '/missing', 'opts' => ['ignoreErrors' => true]],
            ['op' => 'download', 'server' => 1, 'path' => '/data/x', 'to' => $download], ['op' => 'download', 'server' => 2, 'path' => '/data/x', 'to' => $download],
            ['op' => 'probe', 'server' => 0], ['op' => 'stop master', 'server' => 0], $run(0, 'docker ps'),
            ['op' => 'assert managed here', 'server' => 10], $run(10, 'docker ps'), ['op' => 'assert managed here', 'server' => 11], $run(11, 'docker ps'),
        ];
        $run = outsideCompare($world, outsideDatabase(outsideServers(...)), $operations, outsidePhp(...),
            state: fn () => DB::table('server_settings')->orderBy('server_id')->get(['server_id', 'ssh_host_key', 'ssh_host_key_source', 'ssh_host_key_pending'])->toArray() |> json_encode(...));

        // The comparison is not empty: errors, retries and stdin are there.
        expect(array_column(array_slice($run['results'], -4, 2), 'error'))->toBe(['This server is managed by another Coolify instance.', 'Server is disabled.']);
        expect($run['results'][11])->toBe(['error' => 'Server is disabled.', 'value' => null])
            ->and($run['results'][22]['value'])->toBe('back')
            ->and(collect($run['transcript']['ssh'])->where('kind', 'batch')->where('stdin', "refused handshake\n"))->toHaveCount(7)
            ->and(collect($run['transcript']['ssh'])->where('kind', 'mux open')->isNotEmpty())->toBe($mux);
        Queue::assertPushed(ServerConnectionCheckJob::class, 1);
    } finally {
        $world->stop();
    }
})->with(['direct' => false, 'multiplexed' => true]);

it('refuses a server without a readable host key in enforce mode, as PHP does', function () {
    $world = OutsideWorld::start(ssh: [
        ['match' => 'host key scan', 'host' => '10.0.0.6', 'host_key' => null, 'stderr' => 'ssh: connect to host 10.0.0.6 port 22: No route to host', 'exit_code' => 255],
        ['match' => 'host key scan', 'host_key' => null, 'exit_code' => 255],
    ]);
    try {
        $world->usePhp();
        $run = fn (int $server) => ['op' => 'run', 'server' => $server, 'commands' => ['docker ps']];
        $result = outsideCompare($world, outsideDatabase(outsideServers(...)), [$run(5), $run(5), $run(0), $run(0)], outsidePhp(...));
        expect($result['results'][0]['error'])->toEndWith('No route to host')
            ->and(collect($result['transcript']['ssh'])->where('kind', 'host key scan'))->toHaveCount(2);
    } finally {
        $world->stop();
    }
});

it('streams a deployment command with the same call as PHP', function () {
    $world = OutsideWorld::start(ssh: [['match' => 'docker build', 'stdout' => "line\n", 'stderr' => "warning\n", 'exit_code' => 4]]);
    try {
        $world->usePhp();
        $operations = [
            ['op' => 'stream', 'server' => 0, 'command' => 'docker build . | tee log'],
            ['op' => 'stream', 'server' => 1, 'command' => 'docker exec app docker build .'],
            ['op' => 'stream', 'server' => 1, 'command' => 'mkdir -p /data/coolify/x && docker load', 'input' => 'content'],
        ];
        outsideCompare($world, outsideDatabase(outsideServers(...)), $operations, function (array $operation) {
            $server = Server::findOrFail($operation['server']);
            $command = $operation['command'];
            if ($server->isNonRoot()) {
                $command = str_starts_with($command, 'docker exec') ? str_replace('docker exec', 'sudo docker exec', $command) : parseLineForSudo($command, $server);
            }
            $input = $operation['input'] ?? null;
            $process = Process::input($input ?? SshMultiplexingHelper::sshBatchInput($command))
                ->run($input === null ? SshMultiplexingHelper::generateSshBatchCommand($server) : SshMultiplexingHelper::generateSshStdinCommand($server, $command));

            return ['code' => $process->exitCode(), 'output' => ['err' => $process->errorOutput(), 'out' => $process->output()]];
        });
    } finally {
        $world->stop();
    }
});

it('accepts and refuses the same URLs as PHP', function () {
    $cases = json_decode(file_get_contents(base_path('tests/Fixtures/laravel-go/safe-urls.json')), true, flags: JSON_THROW_ON_ERROR);
    $world = OutsideWorld::start();
    try {
        $rules = [
            'public' => [],
            'git source' => ['AllowPrivate' => true],
            'trusted' => ['TrustedHosts' => ['Coolify-Minio']],
            'sftp' => ['Schemes' => ['sftp', 'ftps']],
        ];
        foreach ([[], ['webhook_allow_localhost' => true, 'webhook_allowed_internal_hosts' => $cases['allowlist']]] as $settings) {
            $seeded = outsideDatabase(fn () => InstanceSettings::forceCreate(['id' => 0, ...$settings]));
            $addresses = $cases['hosts'];
            SafeWebhookUrl::resolveHostsUsing(fn (string $host) => $addresses[$host] ?? ['93.184.216.34']);
            $operations = $expected = [];
            $page = route('settings.advanced');
            foreach ($rules as $rule) {
                $php = fn () => new SafeWebhookUrl(trustedInternalHosts: $rule['TrustedHosts'] ?? [], allowPrivateNetworks: $rule['AllowPrivate'] ?? false, schemes: $rule['Schemes'] ?? ['http', 'https']);
                foreach ($cases['urls'] as $url) {
                    $operations[] = ['op' => 'validate url', 'url' => $url, 'rule' => (object) $rule, 'to' => $page];
                    $message = '';
                    $php()->validate('url', $url, function (string $text) use (&$message) {
                        $message = str_replace(':attribute', 'url', $text);
                    });
                    $expected[] = ['value' => $message];
                    $operations[] = ['op' => 'resolve url', 'url' => $url, 'rule' => (object) $rule];
                    $expected[] = outsideResult(fn () => isset($rule['Schemes'])
                        ? SafeWebhookUrl::pinnedAddress($url, $rule['Schemes'])
                        : SafeWebhookUrl::httpClientOptions($url, $rule['TrustedHosts'] ?? [], null, $rule['AllowPrivate'] ?? false)['curl'][CURLOPT_RESOLVE][0] ?? 'not pinned');
                }
            }
            $results = outsideProbe($operations, ['DATABASE_URL' => LaravelGoDatabases::url($seeded), 'PROBE_HOSTS' => json_encode($addresses), 'APP_KEY' => config('app.key')] + $world->goEnvironment());
            foreach ($operations as $index => $operation) {
                if ($operation['op'] === 'resolve url' && isset($results[$index]['value'])) {
                    $results[$index]['value'] = outsidePin($results[$index]['value'], isset($operation['rule']->Schemes));
                }
                expect($results[$index])->toBe($expected[$index], json_encode([$settings, $operation]));
            }
            DB::purge('pgsql');
            LaravelGoDatabases::drop($seeded);
        }
    } finally {
        $world->stop();
    }
});

it('retries, redirects and reports provider requests as PHP does', function () {
    $world = OutsideWorld::start(http: [
        ['match' => '/flaky', 'sequence' => [['status' => 500, 'body' => 'busy'], ['error' => 'connect'], ['status' => 429], ['body' => ['ok' => true]]]],
        ['match' => '/down', 'error' => 'connect'],
        ['match' => '/slow', 'error' => 'timeout'],
        ['match' => '/broken', 'status' => 503, 'body' => str_repeat('é', 100)],
        ['match' => '/denied', 'status' => 422, 'body' => ['error' => ['message' => 'bad/name']]],
        ['match' => '/binary', 'status' => 400, 'body' => "a\u{0001}"],
        ['match' => 'https://api.example.com/found', 'status' => 302, 'headers' => ['Location' => '/target?x=1']],
        ['match' => 'https://api.example.com/temporary', 'status' => 307, 'headers' => ['Location' => '/target']],
        ['match' => 'https://api.example.com/elsewhere', 'status' => 302, 'headers' => ['Location' => 'https://other.example.org/target']],
        ['match' => 'https://api.example.com/loop', 'status' => 302, 'headers' => ['Location' => '/loop']],
        ['match' => '/target', 'body' => 'arrived'],
    ]);
    try {
        $world->usePhp();
        $request = fn (string $method, string $path, array $more = []) => ['op' => 'http', 'method' => $method, 'url' => str_starts_with($path, 'http') ? $path : "https://api.example.com$path", 'token' => 'secret-token', ...$more];
        $json = ['json' => ['name' => 'x/y é <b>', 'n' => 1, 'list' => []]];
        $operations = [
            $request('GET', '/flaky?b=1&a=2', ['tries' => 4]), $request('POST', '/flaky', ['tries' => 3, ...$json]),
            $request('GET', '/down'), $request('POST', '/down', $json), $request('GET', '/slow', ['tries' => 2, 'timeoutMilliseconds' => 5000]),
            $request('GET', '/broken', ['tries' => 3]), $request('GET', '/broken'), $request('GET', '/denied', ['tries' => 3, 'whenServerError' => true]), $request('DELETE', '/binary'),
            $request('GET', '/found'), $request('POST', '/found', $json), $request('POST', '/temporary', $json), $request('GET', '/elsewhere'), $request('GET', '/loop'),
            $request('GET', '/found', ['checked' => true]), $request('POST', '/found', ['checked' => true, 'redirects' => 2, ...$json]), $request('GET', '/elsewhere', ['checked' => true, 'redirects' => 2]),
            $request('GET', 'http://169.254.169.254/latest', ['checked' => true]), $request('GET', 'http://nothing.invalid/', ['checked' => true]),
        ];
        $run = outsideCompare($world, outsideDatabase(fn () => InstanceSettings::forceCreate(['id' => 0])), $operations, function (array $operation) {
            $http = Http::withToken($operation['token']);
            if ($operation['checked'] ?? false) {
                $http->withOptions(SafeWebhookUrl::httpClientOptions($operation['url']) + []);
                if (($operation['redirects'] ?? 0) === 2) {
                    $http->withOptions(['allow_redirects' => SafeWebhookUrl::sameOriginRedirectOptions()]);
                }
            }
            if (isset($operation['timeoutMilliseconds'])) {
                $http->timeout($operation['timeoutMilliseconds'] / 1000);
            }
            if (isset($operation['tries'])) {
                $http->retry($operation['tries'], fn (int $attempt) => $attempt, ($operation['whenServerError'] ?? false)
                    ? fn (Throwable $error) => ! $error instanceof RequestException || $error->response->serverError() : null, throw: false);
            }
            try {
                $response = isset($operation['json']) ? $http->send($operation['method'], $operation['url'], ['json' => $operation['json']]) : $http->send($operation['method'], $operation['url']);
            } catch (TooManyRedirectsException $error) {
                throw new RuntimeException($error->getMessage());
            }

            return ['status' => $response->status(), 'body' => $response->body(), 'message' => (string) $response->toException()?->getMessage()];
        });
        expect($run['results'][0]['value']['status'])->toBe(200)->and($run['transcript']['http'])->not->toBeEmpty()
            ->and(collect($run['transcript']['http'])->where('url', 'https://other.example.org/target')->pluck('headers.authorization')->all())->toBe([null]);
    } finally {
        $world->stop();
    }
});

it('tests an S3 storage with the same signed requests and errors as PHP', function () {
    $error = fn (string $code, string $message) => "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<Error><Code>$code</Code><Message>$message</Message><RequestId>1</RequestId></Error>";
    $list = '<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">%s</ListBucketResult>';
    $world = OutsideWorld::start(http: [
        ['match' => 'continuation-token=next', 'body' => sprintf($list, '<IsTruncated>false</IsTruncated>'), 'headers' => ['Content-Type' => 'application/xml']],
        ['match' => '/paged', 'body' => sprintf($list, '<IsTruncated>true</IsTruncated><NextContinuationToken>next</NextContinuationToken><Contents><Key>a</Key><Size>1</Size><LastModified>2026-01-01T00:00:00.000Z</LastModified></Contents>'), 'headers' => ['Content-Type' => 'application/xml']],
        ['match' => '/denied', 'status' => 403, 'body' => $error('AccessDenied', 'No access'), 'headers' => ['Content-Type' => 'application/xml']],
        ['match' => 's3.example.com/virtual', 'status' => 403, 'body' => $error('SecondLevelDomainForbidden', 'Use virtual hosted style'), 'headers' => ['Content-Type' => 'application/xml']],
        ['match' => '/refused', 'status' => 503, 'body' => $error('SlowDown', 'Connection refused'), 'headers' => ['Content-Type' => 'application/xml']],
        ['match' => '', 'body' => sprintf($list, '<IsTruncated>false</IsTruncated>'), 'headers' => ['Content-Type' => 'application/xml']],
    ]);
    try {
        $world->usePhp();
        $seeded = outsideDatabase(function () {
            InstanceSettings::forceCreate(['id' => 0]);
            Team::factory()->create(['id' => 0]);
            foreach ([
                ['plain', 'http://s3.example.com', 'eu-central-1'], ['paged', 'http://s3.example.com/base', 'us-east-1'], ['denied', 'http://s3.example.com', 'us-east-1'],
                ['virtual', 'http://s3.example.com', 'us-east-1'], ['refused', 'http://s3.example.com', 'us-east-1'], ['bad..name', 'http://s3.example.com', 'us-east-1'],
                ['plain', 'http://10.1.1.1', 'us-east-1'], ['plain', 'http://none.invalid', 'us-east-1'], ['plain', 'http://s3.example.com:9000', 'us-east-1'],
            ] as $index => [$bucket, $endpoint, $region]) {
                S3Storage::forceCreate(['id' => $index + 1, 'uuid' => "storage$index", 'name' => 'S3', 'team_id' => 0, 'bucket' => $bucket, 'endpoint' => $endpoint, 'region' => $region, 'key' => 'AKIDEXAMPLE', 'secret' => 'wJalr/EXAMPLE+KEY']);
            }
        });
        $run = outsideCompare($world, $seeded, array_map(fn (int $id) => ['op' => 'test storage', 'storage' => $id, 'to' => route('settings.advanced')], range(1, 9)), function (array $operation) {
            $storage = S3Storage::findOrFail($operation['storage']);
            $storage->testConnection();

            return ['path_style' => $storage->usesPathStyleEndpoint()];
        }, normalize: function (array $transcript) {
            // The SDK signs its telemetry headers too, and the date differs. The Go unit test checks the signature
            // with the example of the AWS documentation.
            foreach ($transcript['http'] as &$request) {
                expect($request['headers']['x-amz-date'])->toMatch('/^\d{8}T\d{6}Z$/');
                $scope = preg_replace('/(Credential=\w+\/)\d+(\S+),.*/', '$1<date>$2', $request['headers']['authorization']);
                $request['headers'] = ['authorization' => $scope, 'x-amz-content-sha256' => $request['headers']['x-amz-content-sha256']];
            }

            return $transcript;
        });
        expect($run['transcript']['http'])->not->toBeEmpty();
    } finally {
        $world->stop();
    }
});

it('deletes the same unused key files as PHP', function () {
    // Go reads the state of a rotation from the Redis cache of PHP.
    config(['cache.default' => 'redis']);
    $this->travelTo('2026-03-04 05:06:07');
    $world = OutsideWorld::start();
    try {
        $world->usePhp();
        $seeded = outsideDatabase(function () {
            InstanceSettings::forceCreate(['id' => 0]);
            $team = Team::factory()->create(['id' => 0]);
            $key = fn (string $uuid): int => PrivateKey::withoutEvents(fn () => PrivateKey::factory()->create(['uuid' => $uuid, 'team_id' => 0]))->id;
            Server::factory()->create(['uuid' => 'used', 'team_id' => 0, 'private_key_id' => $key('server')]);
            Server::factory()->create(['uuid' => 'gone', 'team_id' => 0, 'private_key_id' => $key('deleted-server'), 'deleted_at' => now()]);
            foreach (['github' => GithubApp::class, 'gitlab' => GitlabApp::class, 'gitea' => GiteaApp::class] as $uuid => $class) {
                $class::withoutEvents(fn () => $class::forceCreate(['uuid' => $uuid, 'name' => $uuid, 'team_id' => 0, 'api_url' => 'https://git.example.com', 'html_url' => 'https://git.example.com', 'private_key_id' => $key($uuid)]));
            }
            $environment = Project::factory()->create(['team_id' => 0])->environments()->sole();
            foreach (['application' => null, 'deleted-application' => now()] as $uuid => $deleted) {
                Application::withoutEvents(fn () => Application::factory()->create(['uuid' => $uuid, 'environment_id' => $environment->id, 'private_key_id' => $key($uuid), 'deleted_at' => $deleted]));
            }
            array_map($key, ['unused', 'queued', 'running', 'next', 'finished', 'no-status', 'locked', 'fresh']);
        });
        $left = [];
        foreach (['php', 'go'] as $runtime) {
            $world->reset();
            LaravelGoDatabases::use($seeded);
            Redis::connection('cache')->flushdb();
            $next = PrivateKey::query()->where('uuid', 'next')->value('id');
            foreach (['queued' => ['status' => 'queued'], 'running' => ['status' => 'running', 'new_private_key_id' => $next], 'finished' => ['status' => 'finished', 'new_private_key_id' => 1], 'no-status' => ['servers' => []]] as $uuid => $state) {
                Cache::put(RotatePrivateKeyJob::cacheKey($uuid), $state, 86400);
            }
            $directory = "$world->directory/storage/app/ssh/keys";
            foreach ([...PrivateKey::query()->pluck('uuid')->map(fn (string $uuid): string => "ssh_key@$uuid"), 'ssh_key@no-record', 'ssh_key@id.root@server', 'ssh_key@unused.lock', 'known_hosts', 'ssh_key@'] as $file) {
                file_put_contents("$directory/$file", 'key');
                touch("$directory/$file", now()->timestamp - 86400 - ($file === 'ssh_key@fresh' ? 0 : 1));
            }
            mkdir("$directory/ssh_key@directory");
            $lock = fopen("$directory/ssh_key@locked.lock", 'c');
            flock($lock, LOCK_EX);
            if ($runtime === 'php') {
                app(CleanupUnusedSshKeys::class)->handle();
            } else {
                $results = outsideProbe([['op' => 'cleanup keys', 'content' => now()->toRfc3339String()]], $world->goEnvironment() + [
                    'APP_KEY' => config('app.key'), 'DATABASE_URL' => LaravelGoDatabases::url($seeded), 'REDIS_PREFIX' => config('database.redis.options.prefix'), 'CACHE_PREFIX' => config('cache.prefix'),
                ]);
                expect($results[0])->toBe(['value' => null]);
            }
            fclose($lock);
            $left[$runtime] = array_values(array_diff(scandir($directory), ['.', '..']));
        }
        DB::purge('pgsql');
        LaravelGoDatabases::drop($seeded);
        $keys = array_values(array_filter($left['php'], fn (string $file): bool => ! str_ends_with($file, '.lock')));
        expect($left['go'])->toBe($left['php'])
            ->and($keys)->toBe(['known_hosts', 'ssh_key@', 'ssh_key@application', 'ssh_key@directory', 'ssh_key@fresh', 'ssh_key@gitea', 'ssh_key@github', 'ssh_key@gitlab', 'ssh_key@id.root@server', 'ssh_key@locked', 'ssh_key@next', 'ssh_key@queued', 'ssh_key@running', 'ssh_key@server']);
    } finally {
        $world->stop();
    }
});

it('removes the same stale SSH connections and processes', function (string $master, bool $reap) {
    $world = OutsideWorld::start(mux: true);
    $seeded = outsideDatabase(function () {
        outsideServers();
        DB::table('servers')->where('id', 6)->update(['deleted_at' => now()]);
    });
    $state = [];
    try {
        $world->usePhp();
        config(['cache.default' => 'redis', 'constants.ssh.mux_orphan_reap_enabled' => $reap, 'constants.ssh.mux_health_check_timeout' => 1]);
        foreach (['php', 'go'] as $runtime) {
            LaravelGoDatabases::use($seeded);
            Redis::connection('cache')->flushdb();
            $processes = $held = [];
            $start = function (string $name, array $descriptors = [['file', '/dev/null', 'r']]) use (&$processes, &$held): int {
                $processes[$name] = proc_open(['sleep', '60'], $descriptors, $pipes);
                $held[$name] = $pipes;

                return proc_get_status($processes[$name])['pid'];
            };
            $owner = $start('owner');
            $world->rules([[
                'match' => 'mux check',
                ...['answers' => ['stderr' => "Master running (pid=$owner)\r\n"], 'fails' => ['exit_code' => 255], 'hangs' => ['delay_ms' => 3000]][$master],
            ], ['match' => 'mux stop', 'exit_code' => $master === 'answers' ? 0 : 255]], []);
            $mux = storage_path('app/ssh/mux');
            mkdir("$mux/other");
            foreach (['mux_server0_0', 'mux_server1_1', 'mux_server1_2', 'mux_server1_01', 'mux_server6_6', 'mux_gone_9', 'mux_server1_1.AbCd', 'other/socket'] as $file) {
                touch("$mux/$file");
            }
            $line = fn (int $pid, string $args, int $age = 600, int $parent = 1): string => sprintf('%7d %7d %7d %s', $pid, $parent, $age, $args);
            $pipe = [['pipe', 'r']];
            $transport = 'cloudflared access ssh --hostname tunnel.example.com';
            $lines = [
                $line($owner, "ssh: $mux/mux_server1_1 [mux]"),
                $line($start('lost the socket'), "ssh: $mux/mux_server1_1 [mux]"),
                $line($start('without a socket'), "ssh: $mux/mux_server2_2 [mux]"),
                $line($start('of an older version'), "/usr/bin/ssh -fN -o ControlMaster=auto -o ControlPath=$mux/mux_server2_2 root@10.0.0.1"),
                $line($start('young master'), "ssh: $mux/mux_server2_2 [mux]", 599),
                $line($retiring = $start('retiring'), "ssh: $mux/mux_server2_2 [mux]"),
                $line($start('of another file'), "ssh: $mux/other/socket [mux]"),
                $line($start('of another program'), 'ssh: /home/user/mux/socket [mux]'),
                $line($start('plain ssh'), "ssh -o ControlPath=$mux/mux_server2_2 -o ProxyCommand=$transport root@10.0.0.1"),
                $line($start('lost tunnel', $pipe), $transport),
                $line($start('young tunnel', $pipe), $transport, 10),
                $line($start('daemon', $pipe), 'cloudflared tunnel run'),
                $line($start('tunnel without a pipe'), $transport),
                $line($start('held tunnel', $pipe), $transport),
                $line($client = $start('client', [['file', '/dev/null', 'r'], 3 => $held['held tunnel'][0]]), 'ssh root@10.0.0.1'),
                $line($start('child tunnel', $pipe), $transport, parent: $client),
            ];
            SshMultiplexingHelper::markMuxProcessAsRetiring((string) $retiring, "$mux/mux_server2_2");
            $directory = dirname($mux, 4);
            file_put_contents("$directory/processes", implode("\n", $lines)."\n");
            file_put_contents("$directory/ps", "#!/bin/sh\n[ \"$*\" = '-ww -eo pid=,ppid=,etimes=,args=' ] && cat '$directory/processes'\n");
            chmod("$directory/ps", 0700);

            if ($runtime === 'php') {
                app(CleanupStaleMultiplexedConnections::class)->handle();
            } else {
                $results = outsideProbe([['op' => 'cleanup mux']], $world->goEnvironment() + [
                    'APP_KEY' => config('app.key'), 'DATABASE_URL' => LaravelGoDatabases::url($seeded), 'REDIS_PREFIX' => config('database.redis.options.prefix'), 'CACHE_PREFIX' => config('cache.prefix'),
                    'COOLIFY_CACHE_URL' => 'redis://127.0.0.1:'.getenv('REDIS_PORT').'/1', 'COOLIFY_QUEUE_URL' => 'redis://127.0.0.1:'.getenv('REDIS_PORT').'/0',
                    'SSH_MUX_ORPHAN_REAP_ENABLED' => $reap ? 'true' : 'false', 'SSH_MUX_HEALTH_CHECK_TIMEOUT' => '1',
                ]);
                expect($results[0])->toBe(['value' => null]);
            }

            $ended = [];
            $deadline = microtime(true) + 0.3;
            do {
                foreach ($processes as $name => $process) {
                    $status = proc_get_status($process);
                    if ($status['signaled']) {
                        $ended[$name] = $status['termsig'];
                    }
                }
                usleep(20_000);
            } while (microtime(true) < $deadline);
            ksort($ended);
            foreach ($processes as $process) {
                proc_terminate($process, 9);
            }
            $calls = $world->transcript()['ssh'];
            $state[$runtime] = [
                'ended' => $ended,
                'files' => array_values(array_diff(scandir($mux), ['.', '..'])),
                'retiring' => count(Redis::connection('cache')->keys('*ssh_mux_retiring_*')),
                'calls' => array_column($calls, 'argv'),
            ];
        }
        DB::purge('pgsql');
        LaravelGoDatabases::drop($seeded);
    } finally {
        $world->stop();
    }

    $all = ['mux_gone_9', 'mux_server0_0', 'mux_server1_01', 'mux_server1_1', 'mux_server1_1.AbCd', 'mux_server1_2', 'mux_server6_6', 'other'];
    expect($state['go'])->toBe($state['php'])
        ->and($state['php']['files'])->toBe(match (true) {
            ! $reap => $all,
            $master === 'answers' => ['mux_server0_0', 'mux_server1_1', 'other'],
            default => ['other'],
        })
        ->and($state['php']['ended'])->toBe(match (true) {
            ! $reap => [],
            // The owner names itself for each socket, so the process of the other file is no owner.
            $master === 'answers' => ['lost the socket' => 9, 'lost tunnel' => 15, 'of an older version' => 9, 'of another file' => 9, 'without a socket' => 9],
            default => ['lost the socket' => 9, 'lost tunnel' => 15, 'of an older version' => 9, 'owner' => 9, 'without a socket' => 9],
        });
})->with([
    'with a master that answers' => ['answers', true],
    'with a master that fails' => ['fails', true],
    'with a master that hangs' => ['hangs', true],
    'without a change in the dry run' => ['answers', false],
]);
