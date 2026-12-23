<?php

use App\Jobs\PullSentinelReportJob;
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

$report = [
    'containers' => [['name' => 'app-1', 'state' => 'running', 'health_status' => 'healthy', 'restart_count' => 0, 'labels' => (object) []]],
    'filesystem_usage_root' => ['used_percentage' => '41.5'],
    'summary' => [
        'cpu' => ['percent' => 12.25], 'memory' => ['used' => 1024, 'total' => 4096], 'load' => ['load1' => 0.5, 'load15' => 2],
        'disk' => [['mount' => '/data', 'used' => 1, 'total' => 2, 'usedPercent' => 50], ['mount' => '/app/db', 'used' => 3, 'total' => 9, 'usedPercent' => 33.3]],
    ],
    'host_usage' => ['window_seconds' => 3600, 'cpu_count' => 4, 'cpu' => ['samples' => 60, 'avg_percent' => 11.5, 'max_percent' => 80], 'memory' => ['samples' => 0, 'avg_used_percent' => 9]],
];
$usage = fn (int $server): array => ["server-usage-disk:$server", "server-usage-summary:$server", "server-usage-host:$server", "sentinel:push-problem:$server", "sentinel:reported-version:$server", "sentinel:push-force:$server"];
$pull = fn (string $body, int $status = 200): array => [['match' => 'api/push-payload', 'stdout' => "$body\n$status"]];
$reply = fn (array $payload, ?string $version = '1.1.5'): array => $pull(json_encode(['payload' => $payload, 'version' => $version]));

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

        'pull: starts an update for a changed report' => $on(PullSentinelReportJob::class, 1, [
            'before' => function () {
                DB::table('servers')->where('id', 1)->update(['sentinel_updated_at' => now()->subHour(), 'sentinel_waiting_since' => now()->subHour()]);
                Server::find(1)->rememberSentinelPushProblem('old');
            },
            'ssh' => $reply($report), 'cache' => $usage(1),
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('PushServerUpdateJob', 'SentinelSynchronized')
                ->not->toContain('CheckAndStartSentinelJob')
                ->and($result['cache']['server-usage-summary:1'][0])->toContain('"diskUsed":3'),
        ]),
        'pull: updates an old Sentinel' => $on(PullSentinelReportJob::class, 0, [
            'before' => fn () => DB::table('servers')->where('id', 0)->update(['sentinel_updated_at' => now()->subSeconds(60)]),
            'ssh' => $reply(['snapshot' => ['complete' => false]] + $report, '1.1.4'), 'cache' => [...$usage(0), 'sentinel:update-dispatched:0'],
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('CheckAndStartSentinelJob')->not->toContain('SentinelSynchronized'),
        ]),
        'pull: a malformed usage does not fail the report' => $on(PullSentinelReportJob::class, 1, [
            'ssh' => $reply(['containers' => [], 'filesystem_usage_root' => ['used_percentage' => 'x'], 'summary' => ['disk' => 'x'], 'host_usage' => []], 'latest'), 'cache' => $usage(1),
        ]),
        'pull: a list as the report' => $on(PullSentinelReportJob::class, 1, ['ssh' => $reply([]), 'cache' => $usage(1)]),
        'pull: a report without containers' => $on(PullSentinelReportJob::class, 1, ['ssh' => $reply(['containers' => null]), 'cache' => $usage(1)]),
        'pull: a reply without a report' => $on(PullSentinelReportJob::class, 1, ['ssh' => $pull('{"payload":"x"}'), 'cache' => $usage(1)]),
        'pull: a Sentinel without pull mode' => $on(PullSentinelReportJob::class, 1, ['ssh' => $pull('404 page not found', 404), 'cache' => $usage(1)]),
        'pull: a refused request' => $on(PullSentinelReportJob::class, 1, ['ssh' => $pull('{"error":"'.str_repeat('no ', 90).'"}', 401), 'cache' => $usage(1)]),
        'pull: a refused request without a reason' => $on(PullSentinelReportJob::class, 1, ['ssh' => $pull('', 503), 'cache' => $usage(1)]),
        'pull: a failed command' => $on(PullSentinelReportJob::class, 1, [
            'ssh' => [['match' => 'api/push-payload', 'exit_code' => 1, 'stderr' => 'Error response from daemon: No such container: coolify-sentinel']], 'cache' => $usage(1),
        ]),
        'pull: skips a server that is not usable' => $on(PullSentinelReportJob::class, 1, ['before' => fn () => $settings(1, ['is_usable' => false]), 'cache' => $usage(1)]),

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
