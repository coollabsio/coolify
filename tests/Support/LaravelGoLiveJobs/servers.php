<?php

use App\Jobs\ServerConnectionCheckJob;
use App\Jobs\ServerStorageCheckJob;
use App\Models\InstanceSettings;
use App\Models\NotificationThrottle;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Notifications\Server\HighDiskUsage;
use App\Notifications\Server\Unreachable;
use Illuminate\Cache\RateLimiter;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Facade;

$model = fn (string $class, int $id): array => ['model' => $class, 'id' => $id];
$hostKey = fn (string $seed): string => 'ssh-ed25519 '.base64_encode(pack('N', 11).'ssh-ed25519'.pack('N', 32).str_pad($seed, 32, 'x'));
$settings = fn (int $server, array $values) => DB::table('server_settings')->where('server_id', $server)->update($values);
$metadata = fn (int $server, array $values) => DB::table('servers')->where('id', $server)->update(['server_metadata' => json_encode($values)]);

/** A case for a job with one server. The cache starts empty, so that no lock or claim of another run is left. */
$on = fn (string $job, int $server, array $case = []): array => [
    ...$case,
    'job' => $job,
    'args' => ['server' => $model('Server', $server)] + ($case['args'] ?? []),
    'outcome' => $case['outcome'] ?? 'done',
    'before' => function () use ($case) {
        Cache::flush();
        // The limiter of the notifications keeps the store of its first use.
        app()->forgetInstance(RateLimiter::class);
        Facade::clearResolvedInstance(RateLimiter::class);
        ($case['before'] ?? fn () => null)();
    },
];

$down = ['match' => 'owner.json', 'exit_code' => 255, 'stderr' => 'ssh: connect to host 192.0.2.10 port 22: Connection refused'];
$docker = [
    ['match' => 'docker version', 'stdout' => '{"Client":{"Version":"28.1.0"},"Server":{"Version":"28.1.1-ce"}}'],
    ['match' => 'docker compose version', 'stdout' => "v2.35.1\n"],
];
$changedKey = fn (string $host): string => "@@@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @@@\nHost key verification failed.";
$claim = fn (string $id, string $at): array => ['claim_id' => $id, 'claimed_at' => $at, 'instance_url' => 'https://a.example.com'];
$marker = fn (string $id, string $at, mixed $url = 'https://b.example.com'): array => ['match' => 'owner.json', 'stdout' => json_encode(['claim_id' => $id, 'claimed_at' => $at, 'instance_url' => $url])];

return [
    'seed' => function () use ($hostKey) {
        InstanceSettings::forceCreate(['id' => 0]);
        $team = Team::factory()->create(['id' => 0]);
        $team->webhookNotificationSettings->update([
            'webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root',
            'server_reachable_webhook_notifications' => true,
        ]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        // 0 is the Coolify host, 1 has a non-root user, 2 is a build server, 3 has no address yet.
        foreach ([0 => 'root', 1 => 'deploy', 2 => 'root', 3 => 'root'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'name' => "server $id", 'team_id' => 0, 'user' => $user, 'ip' => $id === 3 ? '1.2.3.4' : "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'ssh_host_key' => $hostKey('first'), 'server_role' => 'deployment']);
        DB::table('server_settings')->where('server_id', 2)->update(['server_role' => 'build', 'is_sentinel_enabled' => false]);
    },

    'cases' => [
        'connection: saves the versions of a server that works' => $on(ServerConnectionCheckJob::class, 0, [
            'ssh' => $docker,
            'check' => fn (array $result) => expect($result['rows']['server_settings']['changed'][1]['docker_version'][1])->toBe('28.1.1'),
        ]),
        'connection: uses sudo' => $on(ServerConnectionCheckJob::class, 1, ['ssh' => $docker]),
        'connection: learns the host key' => $on(ServerConnectionCheckJob::class, 1, [
            'before' => fn () => $settings(1, ['ssh_host_key' => null]),
            'ssh' => [['match' => 'host key scan', 'host_key' => $hostKey('first')], ...$docker],
        ]),
        'connection: skips a server without an address' => $on(ServerConnectionCheckJob::class, 3),
        'connection: a disabled server is not usable' => $on(ServerConnectionCheckJob::class, 0, ['before' => fn () => $settings(0, ['force_disabled' => true])]),
        'connection: counts the first failure' => $on(ServerConnectionCheckJob::class, 0, [
            'ssh' => [$down],
            'check' => fn (array $result) => expect($result['rows'])->toHaveKey('servers')->not->toHaveKey('server_settings'),
        ]),
        'connection: reports the second failure once' => $on(ServerConnectionCheckJob::class, 0, [
            'before' => fn () => DB::table('servers')->where('id', 0)->update(['unreachable_count' => 1]),
            'ssh' => [$down],
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('Unreachable'),
        ]),
        'connection: sends no second report' => $on(ServerConnectionCheckJob::class, 0, [
            'before' => function () use ($settings) {
                DB::table('servers')->where('id', 0)->update(['unreachable_count' => 7]);
                $settings(0, ['is_reachable' => false, 'is_usable' => false]);
                NotificationThrottle::claim(Server::find(0), Unreachable::class);
            },
            'ssh' => [$down],
        ]),
        'connection: claims no report without a channel' => $on(ServerConnectionCheckJob::class, 0, [
            'before' => function () {
                DB::table('servers')->where('id', 0)->update(['unreachable_count' => 1]);
                DB::table('webhook_notification_settings')->update(['server_unreachable_webhook_notifications' => false]);
            },
            'ssh' => [$down],
        ]),
        'connection: reports the recovery' => $on(ServerConnectionCheckJob::class, 0, [
            'before' => function () use ($settings) {
                DB::table('servers')->where('id', 0)->update(['unreachable_count' => 7]);
                $settings(0, ['is_reachable' => false, 'is_usable' => false]);
                NotificationThrottle::claim(Server::find(0), Unreachable::class);
            },
            'ssh' => $docker,
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('Reachable'),
        ]),
        'connection: a server without Docker is not usable' => $on(ServerConnectionCheckJob::class, 0, ['ssh' => [['match' => 'docker version', 'exit_code' => 127, 'stderr' => 'docker: not found']]]),
        'connection: a Docker client without a server is not usable' => $on(ServerConnectionCheckJob::class, 0, ['ssh' => [['match' => 'docker version', 'stdout' => '{"Client":{"Version":"28.1.0"},"Server":null}'], $docker[1]]]),
        'connection: stops Sentinel on a build server that is usable again' => $on(ServerConnectionCheckJob::class, 2, [
            'before' => fn () => $settings(2, ['is_usable' => false]),
            'ssh' => $docker,
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('StopSentinel'),
        ]),
        'connection: saves a changed host key for the admin' => $on(ServerConnectionCheckJob::class, 1, [
            'ssh' => [['match' => 'owner.json', 'stderr' => $changedKey('1')], ['match' => 'host key scan', 'host_key' => $hostKey('second')], ...$docker],
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('HostKeyChanged')
                ->and($result['rows'])->toHaveKey('audit_events'),
        ]),
        'connection: a changed host key blocks an enforced server' => $on(ServerConnectionCheckJob::class, 1, [
            'before' => fn () => $settings(1, ['is_ssh_host_key_check_enforced' => true]),
            'ssh' => [['match' => 'owner.json', 'exit_code' => 255, 'stderr' => $changedKey('1')], ['match' => 'host key scan', 'host_key' => $hostKey('second')]],
        ]),
        'connection: a pinned key that is still valid is a normal failure' => $on(ServerConnectionCheckJob::class, 1, [
            'before' => fn () => $settings(1, ['is_ssh_host_key_check_enforced' => true]),
            'ssh' => [['match' => 'owner.json', 'exit_code' => 255, 'stderr' => $changedKey('1')], ['match' => 'host key scan', 'host_key' => $hostKey('first')]],
        ]),
        'connection: keeps a server with its own owner marker' => $on(ServerConnectionCheckJob::class, 1, [
            'before' => fn () => $metadata(1, ['os' => 'Debian', 'transfer' => ['status' => 'claimed', 'claim' => $claim('own', '2026-01-02T00:00:00+00:00'), 'owner_marker_conflict' => ['claim_id' => 'other']]]),
            'ssh' => [$marker('own', '2026-01-02T00:00:00+00:00'), ...$docker],
        ]),
        'connection: records an older owner marker' => $on(ServerConnectionCheckJob::class, 1, [
            'before' => fn () => $metadata(1, ['os' => 'Debian', 'transfer' => ['status' => 'claimed', 'claim' => $claim('own', '2026-01-02T00:00:00+00:00')]]),
            'ssh' => [$marker('other', '2026-01-01T00:00:00+00:00'), ...$docker],
            'check' => fn (array $result) => expect($result['rows']['servers']['changed'][1]['server_metadata'][1]['transfer']['owner_marker_conflict']['claim_id'])->toBe('other'),
        ]),
        'connection: does not trust an owner marker without a web address' => $on(ServerConnectionCheckJob::class, 1, [
            'before' => fn () => $metadata(1, ['transfer' => ['status' => 'claimed', 'claim' => $claim('own', '2026-01-02T00:00:00+00:00')]]),
            'ssh' => [$marker('other', '2026-02-01T00:00:00+00:00', 'ftp://b.example.com'), ...$docker],
        ]),

        'storage: reports high usage' => $on(ServerStorageCheckJob::class, 0, [
            'ssh' => [['match' => 'df /', 'stdout' => "91\n"]],
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('HighDiskUsage', '91'),
        ]),
        'storage: uses the value of Sentinel' => $on(ServerStorageCheckJob::class, 1, ['args' => ['percentage' => '92.6']]),
        'storage: usage at the threshold is not high' => $on(ServerStorageCheckJob::class, 1, ['args' => ['percentage' => 80]]),
        'storage: forgets the last report after a recovery' => $on(ServerStorageCheckJob::class, 1, [
            'before' => fn () => NotificationThrottle::claim(Server::find(1), HighDiskUsage::class),
            'args' => ['percentage' => 75],
            'check' => fn (array $result) => expect($result['rows'])->toHaveKey('notification_throttles'),
        ]),
        'storage: keeps the last report just below the threshold' => $on(ServerStorageCheckJob::class, 1, [
            'before' => fn () => NotificationThrottle::claim(Server::find(1), HighDiskUsage::class),
            'args' => ['percentage' => 76],
        ]),
        'storage: ignores a failed command' => $on(ServerStorageCheckJob::class, 1, ['ssh' => [['match' => 'df /', 'exit_code' => 1, 'stderr' => 'no']]]),
        'storage: skips a server that is not usable' => $on(ServerStorageCheckJob::class, 1, ['before' => fn () => $settings(1, ['is_usable' => false])]),
    ],
];
