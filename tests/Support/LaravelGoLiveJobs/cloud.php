<?php

use App\Jobs\ServerCloudProviderStatusCheckJob;
use App\Jobs\ValidateNewCloudServerJob;
use App\Models\CloudProviderToken;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Queue\GoHandoff;
use Illuminate\Cache\RateLimiter;
use Illuminate\Queue\Jobs\SyncJob;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Facade;
use Illuminate\Support\Facades\Redis;
use Tests\Support\LaravelGoQueue;

$hostKey = fn (string $seed): string => 'ssh-ed25519 '.base64_encode(pack('N', 11).'ssh-ed25519'.pack('N', 32).str_pad($seed, 32, 'x'));
$servers = fn (int $id, array $values) => DB::table('servers')->where('id', $id)->update($values);
$settings = fn (int $id, array $values) => DB::table('server_settings')->where('server_id', $id)->update($values);

/** A case for a job with one server. 1 is at Hetzner, 2 at DigitalOcean, 3 at Vultr, 4 at Hostinger, and 5 has no provider. */
$on = fn (string $job, int $server, array $case = []): array => [
    ...$case,
    'job' => $job,
    'args' => ['server' => ['model' => 'Server', 'id' => $server]] + ($case['args'] ?? []),
    'outcome' => $case['outcome'] ?? 'done',
    'before' => function () use ($case) {
        Cache::flush();
        // The limiter keeps the cache of its first use, and with it the notifications of the run before.
        app()->forgetInstance(RateLimiter::class);
        Facade::clearResolvedInstance(RateLimiter::class);
        ($case['before'] ?? fn () => null)();
    },
];
$status = fn (int $server, array $http = [], ?Closure $before = null, ?Closure $check = null): array => $on(ServerCloudProviderStatusCheckJob::class, $server, array_filter(compact('http', 'before', 'check')));
/** The job queues itself again, and Go keeps that job in its own queue. Read it as the job that PHP queues. */
$own = function (array $result): array {
    $key = 'queues:{go-queues:'.config('database.redis.options.prefix').'inbox}:payloads';
    foreach (Redis::connection()->client()->rawCommand('HVALS', $key) as $envelope) {
        (new GoHandoff)->handle(new SyncJob(app(), '{}', 'sync', 'default'), json_decode($envelope, true));
        $result['queued'] = LaravelGoQueue::jobs();
    }

    return $result;
};
$validate = fn (int $server, array $case = []): array => $on(ValidateNewCloudServerJob::class, $server, $case + ['normalize' => $own]);

$hetzner = fn (?string $status, ?string $v4 = '203.0.113.5', ?string $v6 = null): array => [['match' => 'GET https://api.hetzner.cloud/v1/servers/42', 'body' => ['server' => ['id' => 42, 'status' => $status, 'public_net' => ['ipv4' => $v4 ? ['ip' => $v4] : null, 'ipv6' => ['ip' => $v6]]]]]];
$droplet = fn (string $status, ?string $v4 = '203.0.113.6'): array => [['match' => 'GET https://api.digitalocean.com/v2/droplets/501', 'body' => ['droplet' => ['id' => 501, 'status' => $status, 'networks' => ['v4' => $v4 ? [['type' => 'public', 'ip_address' => $v4]] : [], 'v6' => [['type' => 'public', 'ip_address' => '2001:DB8::6']]]]]]];
$vultr = fn (array $instance): array => [['match' => 'GET https://api.vultr.com/v2/instances/abc', 'body' => ['instance' => $instance + ['id' => 'abc', 'main_ip' => '203.0.113.7']]]];
$hostinger = fn (string $state, ?string $ip = '203.0.113.8'): array => [['match' => 'GET https://developers.hostinger.com/api/vps/v1/virtual-machines/17', 'body' => ['id' => 17, 'state' => $state, 'ipv4' => $ip ? [['address' => $ip]] : null]]];
$failed = fn (int $status): array => [['match' => 'GET', 'status' => $status, 'body' => ['message' => 'no', 'error' => 'no']]];
$changedKey = 'WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! Host key verification failed.';

$cases = [
    'status: saves a new status and the first address of Hetzner' => $status(1, $hetzner('running'), check: fn (array $result) => expect($result['rows']['servers']['changed'][1]['ip'][1])->toBe('203.0.113.5')),
    'status: uses the IPv6 network of Hetzner' => $status(1, $hetzner('running', null, '2001:db8:1::/64'), check: fn (array $result) => expect($result['rows']['servers']['changed'][1]['ip'][1])->toBe('2001:db8:1::1')),
    'status: writes nothing for an equal status' => $status(1, $hetzner('initializing', null), check: fn (array $result) => expect($result['rows'])->toBe([])),
    'status: saves a missing status of Hetzner' => $status(1, $hetzner(null, null)),
    'status: keeps a real address and its host key' => $status(1, $hetzner('running'), fn () => $servers(1, ['ip' => '192.0.2.99']), fn (array $result) => expect($result['rows'])->not->toHaveKey('server_settings')),
    'status: keeps the status when Hetzner has no server' => $status(1, $failed(404), check: fn (array $result) => expect($result['rows'])->toBe([])),
    'status: keeps the status when the provider does not answer' => $status(2, [['match' => 'GET', 'error' => 'connect']]),
    'status: forgets the host key of the old address' => $status(1, $hetzner('running'), fn () => $settings(1, ['ssh_host_key' => $hostKey('first'), 'ssh_host_key_source' => 'tofu', 'ssh_host_key_pending' => $hostKey('second')]), fn (array $result) => expect($result['rows'])->toHaveKeys(['server_settings', 'audit_events'])),
    'status: saves the state of a droplet' => $status(2, $droplet('active')),
    'status: uses the IPv6 address of a droplet' => $status(2, $droplet('active', null)),
    'status: marks a missing droplet as deleted' => $status(2, $failed(404), check: fn (array $result) => expect($result['rows']['servers']['changed'][2]['digitalocean_droplet_status'][1])->toBe('deleted')),
    'status: keeps the state of a droplet after an error' => $status(2, $failed(401)),
    'status: ignores an empty droplet' => $status(2, [['match' => 'GET', 'body' => (object) []]]),
    'status: shows a stopped Vultr instance' => $status(3, $vultr(['status' => 'active', 'power_status' => 'stopped'])),
    'status: ignores the empty address of Vultr' => $status(3, $vultr(['status' => 'pending', 'main_ip' => '0.0.0.0', 'v6_main_ip' => ''])),
    'status: marks a missing Vultr instance as deleted' => $status(3, $failed(404)),
    'status: marks a deleted Vultr instance once' => $status(3, $failed(404), fn () => $servers(3, ['vultr_instance_status' => 'deleted'])),
    'status: saves the state of a Hostinger VPS' => $status(4, $hostinger('running')),
    'status: waits for the address of a Hostinger VPS' => $status(4, $hostinger('creating', null)),
    'status: keeps the state when Hostinger has no VPS' => $status(4, $failed(404)),
    'status: skips a server without a provider' => $status(5, check: fn (array $result) => expect($result['outside']['http'])->toBe([])),
    'status: skips a server without a provider id' => $status(1, before: fn () => $servers(1, ['hetzner_server_id' => null])),
    'status: does not ask for a transferred server' => $status(1, $hetzner('running'), fn () => $servers(1, ['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])]), fn (array $result) => expect($result['outside']['http'])->toBe([])),
    'status: does not change a deleted server' => $status(1, $hetzner('running'), fn () => $servers(1, ['deleted_at' => '2026-03-02 00:00:00'])),
    'status: a token that cannot be read is no failure' => $status(1, before: fn () => DB::table('cloud_provider_tokens')->update(['token' => 'broken'])),

    'validate: installs a server that accepts SSH' => $validate(1, [
        'http' => $hetzner('running'),
        'ssh' => [['match' => 'host key scan', 'host_key' => $hostKey('first')]],
        'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('ValidateAndInstallServerJob')->and($result['rows']['server_settings']['changed'][1])->toHaveKey('ssh_host_key'),
    ]),
    'validate: uses the state active of DigitalOcean' => $validate(2, ['http' => $droplet('active'), 'args' => ['attempt' => 7]]),
    'validate: works without a host key' => $validate(1, ['http' => $hetzner('running'), 'ssh' => [['match' => 'host key scan', 'host_key' => null]]]),
    'validate: waits for the start of the server' => $validate(1, [
        'http' => $hetzner('starting'),
        'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('ValidateNewCloudServerJob')->and($result['outside']['ssh'])->toBe([]),
    ]),
    'validate: waits for the address' => $validate(1, ['http' => $hetzner('running', null), 'args' => ['attempt' => 3]]),
    'validate: waits after an error of the provider' => $validate(1, ['http' => $failed(500), 'args' => ['attempt' => 39]]),
    'validate: waits for SSH' => $validate(1, [
        'http' => $hetzner('running'),
        'ssh' => [['match' => 'ls /', 'exit_code' => 255, 'stderr' => 'Connection refused']],
        'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('ValidateNewCloudServerJob'),
    ]),
    'validate: saves that a reachable server stopped answering' => $validate(1, [
        'before' => fn () => $settings(1, ['is_reachable' => true]) + $servers(1, ['unreachable_count' => 2]),
        'http' => $hetzner('running'),
        'ssh' => [['match' => 'ls /', 'exit_code' => 255, 'stderr' => 'Connection refused']],
        'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('Unreachable'),
    ]),
    'validate: resets the failures of a server that answers' => $validate(1, ['before' => fn () => $servers(1, ['unreachable_count' => 2]), 'http' => $hetzner('running')]),
    'validate: gives up after 20 minutes' => $validate(1, [
        'http' => $hetzner('starting'), 'args' => ['attempt' => 40],
        'check' => fn (array $result) => expect($result['queued'])->toBe([])->and($result['rows']['servers']['changed'][1]['validation_logs'][1])->toContain('within 20 minutes'),
    ]),
    'validate: skips a server that is validated now' => $validate(1, ['before' => fn () => $servers(1, ['is_validating' => true]), 'check' => fn (array $result) => expect($result['outside']['http'])->toBe([])]),
    'validate: skips a server that works' => $validate(1, ['before' => fn () => $settings(1, ['is_reachable' => true, 'is_usable' => true]) + $servers(1, ['ip' => '192.0.2.99'])]),
    'validate: skips a transferred server' => $validate(1, ['before' => fn () => $servers(1, ['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])])]),
    'validate: a server without a provider is never ready' => $validate(5),
    'validate: enables a disabled server again' => $validate(1, ['before' => fn () => $settings(1, ['force_disabled' => true]) + $servers(1, ['ip' => '192.0.2.99']), 'http' => $hetzner('running')]),
    'validate: disables the server again when SSH fails' => $validate(1, [
        'before' => fn () => $settings(1, ['force_disabled' => true]) + $servers(1, ['ip' => '192.0.2.99']),
        'http' => $hetzner('running'),
        'ssh' => [['match' => 'ls /', 'exit_code' => 255, 'stderr' => 'Permission denied']],
    ]),
    'validate: saves a changed host key for the admin' => $validate(1, [
        'before' => fn () => $settings(1, ['ssh_host_key' => $hostKey('first'), 'is_ssh_host_key_check_enforced' => true]) + $servers(1, ['ip' => '192.0.2.99']),
        'http' => $hetzner('running'),
        'ssh' => [['match' => 'host key scan', 'host_key' => $hostKey('second')], ['match' => 'ls /', 'exit_code' => 255, 'stderr' => $changedKey]],
        'check' => fn (array $result) => expect($result['rows']['server_settings']['changed'][1])->toHaveKey('ssh_host_key_pending'),
    ]),
    'validate: reads the host key first in enforce mode' => $validate(1, [
        'before' => fn () => $settings(1, ['is_ssh_host_key_check_enforced' => true]) + $servers(1, ['ip' => '192.0.2.99']),
        'http' => $hetzner('running'),
        'ssh' => [['match' => 'host key scan', 'host_key' => $hostKey('first')]],
    ]),
    'validate: uses sudo' => $validate(1, ['before' => fn () => $servers(1, ['user' => 'deploy']), 'http' => $hetzner('running')]),
    'validate: gives the login attempt of Coolify Cloud back' => $validate(1, [
        'env' => ['COOLIFY_CLOUD' => 'true'],
        'before' => function () {
            config(['constants.coolify.self_hosted' => false]);
            Server::throttleValidation(0, '203.0.113.5');
            Server::throttleValidation(0, '203.0.113.5');
        },
        'http' => $hetzner('running'),
        'cache' => ['server-validation:ip:203.0.113.5', 'server-validation:team:0'],
        'check' => fn (array $result) => expect($result['cache']['server-validation:team:0'][0])->toEqual(1),
    ]),
    'validate: leaves a disabled server of Coolify Cloud alone' => $validate(1, [
        'env' => ['COOLIFY_CLOUD' => 'true'],
        'before' => fn () => config(['constants.coolify.self_hosted' => false]) ?? $settings(1, ['force_disabled' => true]),
        'http' => $hetzner('running'),
        'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([]),
    ]),
    'validate: ends when the server is gone' => $validate(404, ['runtimes' => ['go'], 'check' => fn (array $result) => expect($result['rows'])->toBe([])->and($result['queued'])->toBe([])]),
];

return [
    // These jobs must change nothing.
    'idle' => [
        'status: skips a server without a provider',
        'status: skips a server without a provider id',
        'status: does not ask for a transferred server',
        'status: a token that cannot be read is no failure',
        'validate: skips a server that is validated now',
        'validate: skips a server that works',
        'validate: skips a transferred server',
        'validate: ends when the server is gone',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        $team = Team::factory()->create(['id' => 0]);
        $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root', 'server_unreachable_webhook_notifications' => true]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach ([
            1 => ['hetzner', ['hetzner_server_id' => 42, 'hetzner_server_status' => 'initializing']],
            2 => ['digitalocean', ['digitalocean_droplet_id' => 501, 'digitalocean_droplet_status' => 'new']],
            3 => ['vultr', ['vultr_instance_id' => 'abc', 'vultr_instance_status' => 'pending']],
            4 => ['hostinger', ['hostinger_virtual_machine_id' => 17, 'hostinger_virtual_machine_status' => 'initial']],
            5 => [null, []],
        ] as $id => [$provider, $columns]) {
            $token = $provider ? CloudProviderToken::forceCreate(['id' => $id, 'uuid' => "token-$id", 'team_id' => 0, 'provider' => $provider, 'token' => "secret-$id", 'name' => $provider])->id : null;
            Server::factory()->create(['id' => $id, 'name' => "server $id", 'team_id' => 0, 'user' => 'root', 'ip' => Server::PLACEHOLDER_IP, 'private_key_id' => $key->id]);
            DB::table('servers')->where('id', $id)->update($columns + ['cloud_provider_token_id' => $token]);
        }
        DB::table('server_settings')->update(['is_reachable' => false, 'is_usable' => false, 'force_disabled' => false]);
    },
    'cases' => $cases,
];
