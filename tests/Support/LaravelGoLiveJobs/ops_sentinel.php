<?php

use App\Actions\Server\StartSentinel;
use App\Actions\Server\StopSentinel;
use App\Jobs\CheckAndStartSentinelJob;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\Team;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/*
 * The start, the stop and the check of Sentinel. Server 0 is the local server with Traefik, 1 has a non-root user and
 * Caddy, 2 is a swarm manager, and 3 has no proxy.
 */
$settings = fn (int $id, array $values): Closure => fn () => DB::table('server_settings')->where('server_id', $id)->update($values);
$server = fn (int $id, array $values): Closure => fn () => DB::table('servers')->where('id', $id)->update($values);
$all = fn (Closure ...$steps): Closure => function () use ($steps) {
    foreach ($steps as $step) {
        $step();
    }
};
$ref = fn (int $id): array => ['server' => ['model' => 'Server', 'id' => $id]];
$start = fn (int $id, array $more = [], array $args = []): array => $more + ['job' => StartSentinel::class, 'outcome' => 'done', 'args' => $ref($id) + $args + ['restart' => true, 'latestVersion' => '1.2.3']];
$check = fn (int $id, array $ssh = [], array $more = []): array => $more + ['job' => CheckAndStartSentinelJob::class, 'outcome' => 'done', 'args' => $ref($id), 'ssh' => $ssh, 'cache' => ["sentinel:push-problem:$id", "sentinel:stall-restart:$id"]];
$running = fn (string $version, string $push = '', string $status = 'running Up 2 hours (healthy)'): array => [['match' => 'docker ps -a', 'stdout' => "$status\n"], ['match' => 'api/version', 'stdout' => "$version\n$push"]];

// The env file in the start script, decoded.
$environment = function (array $result): string {
    preg_match_all('/echo [^A-Za-z0-9]*([A-Za-z0-9+\/=]{40,})/', stripslashes(json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES)), $matches);

    return implode("\n", array_map(base64_decode(...), $matches[1]));
};
$starts = fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('docker run -d')->and(json_encode($result['queued']))->toContain('SentinelRestarted');
$silent = fn (array $result) => expect(json_encode($result['outside']['ssh']))->not->toContain('docker run -d')->and($result['queued'])->toBe([]);
$untouched = fn (array $result) => expect($result['outside']['ssh'])->toBe([])->and($result['queued'])->toBe([]);
$has = fn (string ...$lines): Closure => fn (array $result) => expect($environment($result))->toContain(...$lines);

return [
    // These jobs must change nothing.
    'idle' => [
        'does not start on a swarm',
        'does not start on a build server',
        'does not start on a disabled server',
        'check: skips an unreachable server',
        'check: skips a swarm',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com', 'public_ipv4' => '192.0.2.1']);
        Team::factory()->create(['id' => 0]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach (['TRAEFIK', 'CADDY', 'TRAEFIK', null] as $id => $type) {
            $server = Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 0, 'user' => $id === 1 ? 'deploy' : 'root', 'ip' => $id === 0 ? 'host.docker.internal' : "192.0.2.1$id", 'private_key_id' => $key->id]);
            $server->proxy->set('type', $type);
            $server->saveQuietly();
        }
        DB::table('servers')->update(['sentinel_updated_at' => '2026-03-04 05:05:37', 'sentinel_waiting_since' => null]);
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'is_sentinel_enabled' => true, 'sentinel_custom_url' => 'https://push.example.com']);
        DB::table('server_settings')->where('server_id', 2)->update(['is_swarm_manager' => true]);
    },

    'cases' => [
        'starts Sentinel on the local server' => $start(0, ['before' => $settings(0, ['sentinel_custom_url' => 'http://coolify:8080']), 'check' => $has('PUSH_ENDPOINT=http://coolify:8080', 'LOG_ARCHIVE_ENABLED=')]),
        'starts Sentinel as a non-root user' => $start(1, ['check' => $starts]),
        'starts Sentinel without a removal and with the published version' => $start(3, ['check' => $starts], ['restart' => false, 'latestVersion' => null]),
        'turns Sentinel on' => $start(1, ['before' => $settings(1, ['is_sentinel_enabled' => false])]),
        'sends metrics, debug and the archive settings' => $start(3, ['before' => $settings(3, ['is_metrics_enabled' => true, 'is_sentinel_debug_enabled' => true, 'is_container_log_archive_enabled' => true, 'log_archive_max_file_mb' => 7, 'sentinel_metrics_history_days' => 9]), 'check' => $has('DEBUG=true', 'COLLECTOR_ENABLED=true', 'LOG_ARCHIVE_MAX_FILE_MB=7')]),
        'reads the log of Traefik' => $start(0, ['before' => $settings(0, ['is_traffic_analytics_enabled' => true]), 'check' => $has('TRAFFIC_ACCESS_LOG_PATH=/data/coolify/proxy/access.log', 'TRAFFIC_IP_MODE=full')]),
        'reads the log of Caddy with GeoIP' => $start(1, ['before' => fn () => tap(ServerSetting::where('server_id', 1)->firstOrFail())->forceFill(['is_traffic_analytics_enabled' => true, 'is_geoip_enabled' => true, 'geoip_maxmind_license_key' => 'license-1', 'traffic_ip_mode' => 'anonymized', 'traffic_topn' => 0, 'traffic_sample_threshold' => 12])->saveQuietly(), 'check' => $has('GEOIP_MAXMIND_LICENSE_KEY=license-1', 'TRAFFIC_IP_MODE=anonymized', 'TRAFFIC_TOPN=50')]),
        'does not send a license without GeoIP' => $start(1, ['before' => fn () => tap(ServerSetting::where('server_id', 1)->firstOrFail())->forceFill(['is_traffic_analytics_enabled' => true, 'is_geoip_enabled' => false, 'geoip_maxmind_license_key' => 'license-1'])->saveQuietly()]),
        'does not read a log without a proxy' => $start(3, ['before' => $settings(3, ['is_traffic_analytics_enabled' => true])]),
        'mounts the log on a build server without creating it' => $start(1, ['before' => $settings(1, ['is_traffic_analytics_enabled' => true, 'server_role' => 'build', 'is_build_server_sentinel_enabled' => true]), 'check' => $starts]),
        'pulls the report over SSH' => $start(1, ['before' => $settings(1, ['is_sentinel_pull_enabled' => true, 'sentinel_push_interval_seconds' => 100]), 'cache' => ['sentinel:pull-due:1'], 'check' => $has("PUSH_ENABLED=false\nPUSH_ENDPOINT=")]),
        'pulls the report without an address' => $start(1, ['before' => $all($settings(1, ['is_sentinel_pull_enabled' => true, 'sentinel_custom_url' => null]), fn () => DB::table('instance_settings')->update(['fqdn' => null, 'public_ipv4' => null])), 'env' => ['APP_URL' => 'http://localhost'], 'cache' => ['sentinel:pull-due:1']]),
        'saves the address of the instance' => $start(1, ['before' => $settings(1, ['sentinel_custom_url' => null]), 'check' => $has('PUSH_ENDPOINT=https://coolify.example.com')]),
        'saves the public address' => $start(1, ['before' => $all($settings(1, ['sentinel_custom_url' => '']), fn () => DB::table('instance_settings')->update(['fqdn' => null])), 'check' => $has('PUSH_ENDPOINT=http://192.0.2.1:8000')]),
        'replaces the host gateway on the local server' => $start(0, ['before' => $settings(0, ['sentinel_custom_url' => 'http://HOST.docker.internal:8000']), 'check' => $has('PUSH_ENDPOINT=http://coolify:8080')]),
        'fails without an address' => $start(1, ['outcome' => 'failed', 'before' => $all($settings(1, ['sentinel_custom_url' => null]), fn () => DB::table('instance_settings')->update(['fqdn' => null, 'public_ipv4' => null])), 'env' => ['APP_URL' => 'http://localhost']]),
        'refuses a line break in the address' => $start(1, ['outcome' => 'failed', 'before' => $settings(1, ['sentinel_custom_url' => "https://push.example.com\nA=b"])]),
        'uses another registry' => $start(1, ['before' => fn () => DB::table('instance_settings')->update(['docker_registry_url' => 'ghcr.io']), 'check' => fn (array $result) => expect(json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES))->toContain('ghcr.io/coollabsio/sentinel:1.2.3')]),
        'keeps the waiting state after a failed start' => $start(1, ['outcome' => 'failed', 'ssh' => [['match' => 'docker run -d', 'exit_code' => 1, 'stderr' => 'no such image']]]),
        'starts without a container to remove' => $start(1, ['ssh' => [['match' => 'docker rm -f coolify-sentinel', 'sequence' => [['exit_code' => 1, 'stderr' => 'No such container'], []]]]]),
        'does not start on a swarm' => $start(2, ['check' => $untouched]),
        'does not start on a build server' => $start(1, ['before' => $settings(1, ['server_role' => 'build']), 'check' => $untouched]),
        'does not start on a disabled server' => $start(1, ['before' => $settings(1, ['force_disabled' => true]), 'check' => $untouched]),
        'does not start without its server' => $start(99, ['outcome' => 'failed', 'runtimes' => ['go'], 'check' => $untouched]),

        'stops Sentinel' => ['job' => StopSentinel::class, 'outcome' => 'done', 'args' => $ref(1)],
        'stops a missing Sentinel' => ['job' => StopSentinel::class, 'outcome' => 'done', 'args' => $ref(0), 'ssh' => [['match' => 'docker rm', 'exit_code' => 1]]],

        'check: starts a missing Sentinel' => $check(1, [], ['check' => $starts]),
        'check: starts a stopped Sentinel' => $check(0, $running('', '', 'exited Exited (1) 2 hours ago'), ['check' => $starts]),
        'check: restarts an unhealthy Sentinel' => $check(1, $running('99.0.0', '', 'running Up 2 hours (unhealthy)'), ['check' => $starts]),
        'check: updates an old Sentinel' => $check(1, $running('0.0.1'), ['check' => $starts]),
        'check: updates an old Sentinel during the pause of restarts' => $check(1, $running('0.0.1', '{"consecutive_failures":3,"last_error":"refused"}'), ['before' => fn () => Cache::put('sentinel:stall-restart:1', true, 600), 'check' => $starts]),
        'check: keeps a current Sentinel' => $check(1, $running('99.0.0', '{"consecutive_failures":0,"last_error":"old"}'), ['check' => $silent]),
        'check: keeps a Sentinel that starts' => $check(1, $running(''), ['check' => $silent]),
        'check: remembers the push error' => $check(1, $running('99.0.0', '{"consecutive_failures":3,"last_error":"dial tcp: '.str_repeat('é', 600).'"}'), ['check' => $silent]),
        'check: ignores another push status' => $check(1, $running('99.0.0', '[1]'), ['check' => $silent]),
        'check: ignores an empty push error' => $check(1, $running('99.0.0', '{"consecutive_failures":3,"last_error":" "}'), ['check' => $silent]),
        'check: ignores a failed version command' => $check(1, [$running('')[0], ['match' => 'api/version', 'exit_code' => 1]], ['check' => $silent]),
        'check: restarts a silent Sentinel' => $check(1, $running('99.0.0'), ['before' => $server(1, ['sentinel_updated_at' => '2026-03-04 04:56:06']), 'check' => $starts]),
        'check: waits ten minutes for a report' => $check(1, $running('99.0.0'), ['before' => $server(1, ['sentinel_updated_at' => '2026-03-04 04:56:07']), 'check' => $silent]),
        'check: waits three push intervals for a report' => $check(1, $running('99.0.0'), ['before' => $all($server(1, ['sentinel_updated_at' => '2026-03-04 04:46:07']), $settings(1, ['sentinel_push_interval_seconds' => 400])), 'check' => $silent]),
        'check: counts from the last start' => $check(1, $running('99.0.0'), ['before' => $server(1, ['sentinel_updated_at' => '2026-02-01 00:00:00', 'sentinel_waiting_since' => '2026-03-04 05:00:00']), 'check' => $silent]),
        'check: restarts a silent Sentinel once an hour' => $check(1, $running('99.0.0'), ['before' => $all($server(1, ['sentinel_updated_at' => '2026-03-04 04:00:00']), fn () => Cache::put('sentinel:stall-restart:1', true, 600)), 'check' => $silent]),
        'check: fails when SSH fails' => $check(1, [['match' => 'docker ps -a', 'exit_code' => 1, 'stderr' => 'Cannot connect to the Docker daemon']], ['outcome' => 'failed']),
        'check: skips an unreachable server' => $check(1, [], ['before' => $settings(1, ['is_reachable' => false]), 'check' => $untouched]),
        'check: skips a swarm' => $check(2, [], ['check' => $untouched]),
        'check: does not run without its server' => $check(99, [], ['outcome' => 'failed', 'runtimes' => ['go'], 'check' => $untouched]),
    ],
];
