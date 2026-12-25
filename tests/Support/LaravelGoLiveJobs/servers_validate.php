<?php

use App\Actions\Server\ValidateServer;
use App\Jobs\ValidateAndInstallServerJob;
use App\Models\CloudProviderToken;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\SslCertificate;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Cache\RateLimiter;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Facade;

/*
 * Server 0 has Traefik, 1 has a custom proxy and a non-root user, 2 is a build server, and 3 has Traefik and a non-root
 * user.
 */
$settings = fn (int $server, array $values): Closure => fn () => DB::table('server_settings')->where('server_id', $server)->update($values);
$proxy = fn (int $id, array $values): Closure => function () use ($id, $values) {
    $server = Server::findOrFail($id);
    foreach ($values as $key => $value) {
        $server->proxy->set($key, $value);
    }
    $server->saveQuietly();
};
$ports = fn (string ...$ports): string => "services:\n  traefik:\n    container_name: coolify-proxy\n    image: traefik\n    ports:\n".implode('', array_map(fn (string $port): string => "      - $port\n", $ports));
$say = fn (string $match, string $stdout): array => ['match' => $match, 'stdout' => $stdout];
$fail = fn (string $match, string $stderr = 'boom', int $code = 1): array => ['match' => $match, 'exit_code' => $code, 'stderr' => $stderr];
$os = fn (string $id, string $like = ''): array => $say('cat /etc/os-release', "NAME=\"Linux\"\nID=$id\nID_LIKE=\"$like\"\nVERSION_ID=\"12\"\n");
$tools = [$say('command -v git', '/usr/bin/git'), $say('command -v curl', '/usr/bin/curl'), $say('command -v jq', '/usr/bin/jq')];
$docker = [
    $say('command -v docker', '/usr/bin/docker'),
    $say('docker version --format json', '{"Client":{"Version":"28.1.0"},"Server":{"Version":"28.1.1-ce"}}'),
    $say('docker compose version --short', "2.35.1\n"),
    $say('docker compose version', 'Docker Compose version v2.35.1'),
    $say('docker version', 'Client: ...'),
];
$details = [
    $say('---PRETTY_NAME---', "---PRETTY_NAME---\nDebian GNU/Linux 12\n---ARCH---\nx86_64\n---KERNEL---\n6.1.0-18-amd64\n---CPUS---\n8\n---MEMORY---\n16777216000\n---UPTIME_SINCE---\n2026-01-01 10:00:00\n---DOCKER---\n28.1.1\n---COMPOSE---\nv2.35.1\n---GPUS---\n0, GPU-aaaa, 24564, NVIDIA GeForce RTX 4090, 24GB\n[N/A], x, 1, broken\n1, GPU-bbbb, [N/A], T4\n---NVIDIA_TOOLKIT---\n/usr/bin/nvidia-ctk\n"),
];
$ready = [...$details, $os('debian'), ...$tools, ...$docker];
$free = $say('port_conflict', "port_free\n");

/** Each runtime makes its own certificate. It must be for the CA name, and 10 years valid. */
$normalize = fn (array $result): array => json_decode(preg_replace_callback(
    '~-----BEGIN (CERTIFICATE|[A-Z ]*PRIVATE KEY)-----.*?-----END \\1-----(\\\\n)?~s',
    function (array $match): string {
        $certificate = $match[1] === 'CERTIFICATE' ? openssl_x509_parse(str_replace(['\\n', '\\/'], ["\n", '/'], $match[0])) : null;

        return $certificate === null ? 'a key' : 'a certificate of '.$certificate['subject']['CN'].' for '.round(($certificate['validTo_time_t'] - $certificate['validFrom_time_t']) / 86400).' days';
    },
    json_encode($result, JSON_THROW_ON_ERROR),
), true, flags: JSON_THROW_ON_ERROR);

$on = fn (int $server, array $ssh, ?Closure $before = null, array $case = []): array => $case + [
    'job' => ValidateAndInstallServerJob::class,
    'args' => ['server' => ['model' => 'Server', 'id' => $server], 'numberOfTries' => $case['tries'] ?? 0],
    'outcome' => 'done',
    'normalize' => $normalize,
    'ssh' => $ssh,
    'before' => function () use ($before) {
        Cache::flush();
        // The limiter of the notifications keeps the store of its first use.
        app()->forgetInstance(RateLimiter::class);
        Facade::clearResolvedInstance(RateLimiter::class);
        $before && $before();
    },
];
$tried = fn (int $tries): array => ['args' => ['server' => ['model' => 'Server', 'id' => 1], 'numberOfTries' => $tries]];
// The action of the API checks a server and installs nothing.
$check = fn (int $server, array $ssh, ?string $refusal = null, ?Closure $before = null, array $case = []): array => $on($server, $ssh, $before, $case + [
    'job' => ValidateServer::class,
    'args' => ['server' => ['model' => 'Server', 'id' => $server]],
    'outcome' => $refusal === null ? 'done' : 'failed',
    'check' => fn (array $result) => $refusal === null || expect($result['rows']['servers']['changed'][$server]['validation_logs'][1])->toContain($refusal),
]);
$cloud = fn (string $provider, array $columns, bool $token = true): Closure => fn () => DB::table('servers')->where('id', 1)->update($columns + [
    'cloud_provider_token_id' => $token ? CloudProviderToken::forceCreate(['uuid' => 'token-1', 'team_id' => 0, 'provider' => $provider, 'token' => 'secret', 'name' => 'cloud'])->id : null,
]);
$provider = fn (string $url, array|int $reply): array => ['http' => [is_int($reply) ? ['match' => "GET $url", 'status' => $reply, 'body' => ['error' => 'no']] : ['match' => "GET $url", 'body' => $reply]]];
$hetzner = fn (string|int $status): array => $provider('https://api.hetzner.cloud/v1/servers/42', is_int($status) ? $status : ['server' => ['id' => 42, 'status' => $status, 'public_net' => ['ipv4' => ['ip' => '192.0.2.11']]]]);
$vultr = fn (string|int $status): array => $provider('https://api.vultr.com/v2/instances/abc', is_int($status) ? $status : ['instance' => ['id' => 'abc', 'status' => $status, 'main_ip' => '192.0.2.11']]);
$droplet = fn (string|int $status): array => $provider('https://api.digitalocean.com/v2/droplets/42', is_int($status) ? $status : ['droplet' => ['id' => 42, 'status' => $status, 'networks' => ['v4' => []]]]);
$hostinger = fn (string|int $status): array => $provider('https://developers.hostinger.com/api/vps/v1/virtual-machines/42', is_int($status) ? $status : ['id' => 42, 'state' => $status, 'ipv4' => []]);
$with = fn (string $ports): Closure => $proxy(0, ['last_saved_proxy_configuration' => $ports]);

return [
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        $team = Team::factory()->create(['id' => 0]);
        $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root', 'server_reachable_webhook_notifications' => true]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach ([0 => ['root', 'TRAEFIK'], 1 => ['deploy', 'NONE'], 2 => ['root', 'TRAEFIK'], 3 => ['deploy', 'TRAEFIK']] as $id => [$user, $type]) {
            $server = Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server $id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
            foreach (['type' => $type, 'status' => 'exited', 'unknown_host_status' => 404] as $name => $value) {
                $server->proxy->set($name, $value);
            }
            $server->saveQuietly();
            if (! StandaloneDocker::where('server_id', $id)->exists()) {
                StandaloneDocker::withoutEvents(fn () => StandaloneDocker::forceCreate(['uuid' => "docker-$id", 'name' => 'coolify', 'network' => 'coolify', 'server_id' => $id]));
            }
        }
        $hostKey = 'ssh-ed25519 '.base64_encode(pack('N', 11).'ssh-ed25519'.pack('N', 32).str_pad('first', 32, 'x'));
        DB::table('server_settings')->update(['is_reachable' => false, 'is_usable' => false, 'force_disabled' => false, 'ssh_host_key' => $hostKey, 'server_role' => 'deployment']);
        DB::table('server_settings')->where('server_id', 2)->update(['server_role' => 'build']);
        // The certificate of server 0 is there, and the installation makes the one of server 1.
        SslCertificate::forceCreate(['server_id' => 0, 'is_ca_certificate' => true, 'ssl_certificate' => 'ca', 'ssl_private_key' => 'key', 'valid_until' => now()->addYear(), 'common_name' => 'ca', 'subject_alternative_names' => []]);
    },

    'cases' => [
        'a valid server with a non-root user and a custom proxy' => $on(1, $ready),
        'a valid build server' => $on(2, $ready),
        'a valid server without details' => $on(1, [$os('ubuntu'), ...$tools, ...$docker]),
        'a valid server keeps the transfer state of its details' => $on(1, $ready, fn () => DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode(['os' => 'old', 'transfer' => ['status' => 'exporting']])])),
        'a server that was unreachable' => $on(1, $ready, fn () => DB::table('servers')->where('id', 1)->update(['unreachable_count' => 3])),
        'a transferred server' => $on(1, [], fn () => DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])])),
        'a server that does not answer' => $on(1, [$fail('', 'ssh: connect to host <b>"192.0.2.11"</b> port 22: Connection refused', 255)]),

        'an unsupported system' => $on(1, [$os('void')]),
        'an old Amazon Linux' => $on(1, [$say('cat /etc/os-release', "ID=\"amzn\"\nVERSION_ID=\"2\"\n")]),
        'a system that is like a supported one' => $on(1, [$os('manjaro', 'arch'), ...$tools, ...$docker]),
        'a system without a readable name' => $on(1, [$fail('cat /etc/os-release', "it's <gone>")]),

        'installs the missing commands on Debian' => $on(1, [$os('debian'), $tools[0]]),
        'installs the missing commands on Rocky' => $on(0, [$os('rocky'), $tools[0]], $with($ports('"80:80"'))),
        'installs the missing commands on SUSE' => $on(1, [$os('sles')]),
        'installs the missing commands on Arch' => $on(1, [$os('arch')]),
        'installs the missing commands on Alpine' => $on(1, [$os('alpine')]),
        'stops after three installations of the commands' => $on(1, [$os('debian'), $tools[1]], null, $tried(3)),

        'installs Docker on Debian' => $on(1, [$os('raspbian'), ...$tools, $fail('command -v docker')], null, $tried(2)),
        'installs Docker on Rocky' => $on(0, [$os('rocky'), ...$tools, $fail('command -v docker')], $with($ports('"80:80"'))),
        'installs nothing on the machine of a developer' => ['env' => ['APP_ENV' => 'local']] + $on(0, [$os('debian'), ...$tools, $fail('command -v docker')], function () use ($with, $ports) {
            config(['app.env' => 'local']);
            $with($ports('"80:80"'))();
        }),
        'installs Docker on SUSE' => $on(1, [$os('opensuse-leap'), ...$tools, $fail('command -v docker')]),
        'installs Docker on Arch' => $on(1, [$os('arch'), ...$tools, $fail('command -v docker')]),
        'installs Docker on Alpine' => $on(1, [$os('alpine'), ...$tools, $fail('command -v docker')]),
        'installs Docker when the engine does not run' => $on(1, [$os('debian'), ...$tools, $docker[0], $docker[3], $fail('docker version')]),
        'installs Docker without Docker Compose' => $on(1, [$os('debian'), ...$tools, $docker[0], $fail('docker compose version'), $docker[4]]),
        'installs Docker and makes the missing destination' => $on(1, [$os('debian'), ...$tools, $fail('command -v docker')], fn () => DB::table('standalone_dockers')->where('server_id', 1)->delete(), [
            // PHP does not run the network commands of a new destination in a unit test.
            'normalize' => function (array $result) use ($normalize): array {
                $result['outside']['ssh'] = array_values(array_filter($result['outside']['ssh'], fn (array $call): bool => ! str_contains($call['stdin'] ?? '', 'docker network connect')));

                return $normalize($result);
            },
        ]),
        'installs Docker on a swarm worker' => $on(1, [$os('debian'), ...$tools, $fail('command -v docker')], $settings(1, ['is_swarm_worker' => true])),
        'stops after three installations of Docker' => $on(1, [$os('debian'), ...$tools, $fail('command -v docker')], null, $tried(3)),

        'an old Docker Engine' => $on(1, [$os('debian'), ...$tools, $say('docker version --format json', '{"Server":{"Version":"23.0.6"}}'), ...$docker]),
        'a Docker Engine without a readable version' => $on(1, [$os('debian'), ...$tools, $say('docker version --format json', "Welcome!\n{}"), ...$docker]),
        'a Docker Engine without a readable version as root' => $on(2, [$os('debian'), ...$tools, $fail('docker version --format json'), ...$docker]),

        'starts the proxy' => $on(0, [$free, ...$ready], $with($ports('"80:80"'))),
        'starts the proxy with a non-root user' => $on(3, [$free, ...$ready], $proxy(3, ['last_saved_proxy_configuration' => $ports('"443:443/tcp"')])),
        'starts the proxy of a swarm' => $on(0, $ready, $settings(0, ['is_swarm_manager' => true])),
        'does not start the running proxy of a swarm' => $on(0, [$say('docker service ls', '{"Name":"coolify-proxy_traefik","Replicas":"1/1"}'), ...$ready], $settings(0, ['is_swarm_worker' => true])),
        'starts a stopped proxy' => $on(0, [$free, ...$ready], $proxy(0, ['last_saved_proxy_configuration' => $ports('"80:80"'), 'force_stop' => true])),
        'does not start a running proxy' => $on(0, [$say('docker inspect --format', '{"State":{"Status":"running"}}'), ...$ready], $with($ports('"80:80"'))),
        'starts a proxy that exited' => $on(0, [$say('docker inspect --format', '{"State":{"Status":"exited"}}'), $free, ...$ready], $with($ports('"80:80"'))),
        'does not start the proxy of a tunnel' => $on(0, $ready, fn () => [$with($ports('"80:80"'))(), $settings(0, ['is_cloudflare_tunnel' => true])()]),
        'does not start the proxy on a used port' => $on(0, [$say('port_conflict', "port_conflict|LISTEN 0 511 0.0.0.0:80\n"), ...$ready], $with($ports('"80:80"'))),
        'starts the proxy when the port check fails' => $on(0, [$fail('port_conflict'), ...$ready], $with($ports('"80:80"'))),
        'checks the port on one address' => $on(0, [$free, ...$ready], $with($ports('"100.64.0.1:443:443"', '"[2001:DB8:0::1]:443:443"', '"100.64.0.1:443:444"'))),
        'checks a port once for all addresses' => $on(0, [$free, ...$ready], $with($ports('"100.64.0.1:80:80"', '"0.0.0.0:80:80"'))),
        'checks a port with a default' => $on(0, [$free, ...$ready], $with($ports('"${PORT:-8080}:80"', '"${OTHER}:81"', '"9000-9010:9000-9010"', '"127.0.0.1::82"'))),
        'checks a port in the long syntax' => $on(0, [$free, ...$ready], $with($ports("target: 80\n        published: '8081'\n        host_ip: 10.0.0.1", "target: 443\n        published: '\${TLS}'"))),
        'checks a port without a host port' => $on(0, [$free, ...$ready], $with($ports('8082'))),
        'starts a proxy with only variable ports' => $on(0, $ready, $with($ports('"${PORT}:80"'))),
        'does not start a proxy without ports' => $on(0, $ready, $with("services:\n  traefik:\n    container_name: coolify-proxy\n    image: traefik\n")),
        'does not start a proxy with invalid ports' => $on(0, $ready, $with($ports('"99999:80"'))),

        'checks a valid server' => $check(1, $ready),
        'checks a valid server as root' => $check(0, $ready, before: fn () => DB::table('servers')->where('id', 0)->update(['validation_logs' => 'old'])),
        'checks a build server' => $check(2, $ready),
        'does not check a transferred server' => $check(1, [], 'was transferred', fn () => DB::table('servers')->where('id', 1)->update(['is_validating' => true, 'server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])])),
        'refuses a server that does not answer' => $check(1, [$fail('', 'ssh: connect to host <b>"192.0.2.11"</b> port 22: Connection refused', 255)], 'Server is not reachable'),
        'refuses an unsupported system' => $check(1, [$os('void')], 'OS type is not supported'),
        'fails without a readable system' => $check(1, [$fail('cat /etc/os-release', 'gone')], case: ['outcome' => 'failed']),
        'refuses a server without the commands' => $check(1, [$os('debian'), $tools[1]], 'Prerequisites (git, jq) are not installed'),
        'refuses a server without Docker' => $check(1, [$os('debian'), ...$tools, $fail('command -v docker')], 'Docker Engine is not installed'),
        'refuses a server without Docker Compose' => $check(0, [$os('debian'), ...$tools, $docker[0], $fail('docker compose version'), $docker[4]], 'Docker Engine is not installed'),
        'refuses an old Docker Engine' => $check(1, [$os('debian'), ...$tools, $say('docker version --format json', '{"Server":{"Version":"23.0.6"}}'), ...$docker], 'Docker Engine 23.0.6 is installed'),
        'refuses a Docker Engine without a readable version' => $check(1, [$os('debian'), ...$tools, $say('docker version --format json', "Welcome!\n{}"), ...$docker], 'could not read the Docker Engine version'),
        'checks a running Hetzner server' => $check(1, $ready, before: $cloud('hetzner', ['hetzner_server_id' => 42]), case: $hetzner('running')),
        'refuses a Hetzner server that is off' => $check(1, [], 'Power it on', $cloud('hetzner', ['hetzner_server_id' => 42]), $hetzner('off')),
        'refuses a Hetzner server that starts' => $check(1, [], 'Wait until it is running', $cloud('hetzner', ['hetzner_server_id' => 42]), $hetzner('starting')),
        'checks a Hetzner server when Hetzner fails' => $check(1, $ready, before: $cloud('hetzner', ['hetzner_server_id' => 42]), case: $hetzner(401)),
        'uses the stored status without a token' => $check(1, [], 'Power it on', $cloud('hetzner', ['hetzner_server_id' => 42, 'hetzner_server_status' => 'off'], false)),
        'checks an active Vultr instance' => $check(1, $ready, before: $cloud('vultr', ['vultr_instance_id' => 'abc']), case: $vultr('active')),
        'refuses a suspended Vultr instance' => $check(1, [], 'Vultr instance is suspended', $cloud('vultr', ['vultr_instance_id' => 'abc']), $vultr('suspended')),
        'refuses a deleted Vultr instance' => $check(1, [], 'Relink this server', $cloud('vultr', ['vultr_instance_id' => 'abc']), $vultr(404)),
        'fails when Vultr fails' => $check(1, $ready, before: $cloud('vultr', ['vultr_instance_id' => 'abc']), case: $vultr(401) + ['outcome' => 'failed']),
        'refuses a droplet that is off' => $check(1, [], 'droplet is off', $cloud('digitalocean', ['digitalocean_droplet_id' => 42]), $droplet('off')),
        'refuses a deleted droplet' => $check(1, [], 'Relink this server', $cloud('digitalocean', ['digitalocean_droplet_id' => 42]), $droplet(404)),
        'refuses a stopped Hostinger VPS' => $check(1, [], 'Hostinger VPS is stopped', $cloud('hostinger', ['hostinger_virtual_machine_id' => 42]), $hostinger('stopped')),
    ],
];
