<?php

use App\Jobs\CheckTraefikVersionForServerJob;
use App\Jobs\CheckTraefikVersionJob;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/*
 * The checks for a newer Traefik version. Server 0 and 1 run Traefik, 1 has a non-root user, 2 has a stopped Traefik,
 * and 3 runs Caddy.
 */
$versions = ['v3.7' => '3.7.4', 'v3.6' => '3.6.9', 'v3.10' => '3.10.1', 'v2.11' => '2.11.30'];
$old = ['current' => '3.10.0', 'latest' => '3.10.1', 'type' => 'patch_update', 'checked_at' => '2026-01-01T00:00:00+00:00'];
$info = fn (int $id, ?array $info): Closure => fn () => DB::table('servers')->where('id', $id)->update(['traefik_outdated_info' => $info ? json_encode($info) : null, 'detected_traefik_version' => '3.0.0']);
$check = fn (int $id, array $ssh = [], array $more = []): array => $more + [
    'job' => CheckTraefikVersionForServerJob::class, 'outcome' => 'done', 'ssh' => $ssh,
    'args' => ['server' => ['model' => 'Server', 'id' => $id], 'traefikVersions' => $versions],
];
$version = fn (string $version, string $image = 'traefik:v3'): array => [['match' => 'traefik version', 'stdout' => "$version\n"], ['match' => '.Config.Image}}', 'stdout' => "$image\n"]];
$image = fn (string $image, array $first = []): array => [...$first, ['match' => 'timeout -k 5s 20s docker exec', 'exit_code' => 1], ['match' => '.Config.Image}}', 'stdout' => "$image\n"]];
$notifies = fn (string $type): Closure => fn (array $result) => expect(json_encode($result['queued']))->toContain('TraefikVersionOutdated')->and(json_encode($result['rows']))->toContain($type);
$silent = fn (array $result) => expect(json_encode($result['queued']))->not->toContain('TraefikVersionOutdated');

return [
    // These jobs must change nothing.
    'idle' => [
        'changes nothing without old data',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        Team::factory()->create(['id' => 0])->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root', 'traefik_outdated_webhook_notifications' => true]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach ([['TRAEFIK', 'running'], ['TRAEFIK', 'running'], ['TRAEFIK', 'exited'], ['CADDY', 'running']] as $id => [$type, $status]) {
            $server = Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 0, 'user' => $id === 1 ? 'deploy' : 'root', 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
            $server->proxy->set('type', $type);
            $server->proxy->set('status', $status);
            $server->saveQuietly();
        }
        DB::table('servers')->whereIn('id', [0, 3])->update(['detected_traefik_version' => '3.0.0', 'traefik_outdated_info' => '{"type":"patch_update"}']);
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        DB::table('server_settings')->where('server_id', 1)->update(['is_usable' => false]);
    },

    'cases' => [
        'starts a check for each Traefik server' => ['job' => CheckTraefikVersionJob::class, 'outcome' => 'done', 'check' => fn (array $result) => expect($result['queued'])->toHaveCount(2)],
        'uses the versions that PHP cached' => ['job' => CheckTraefikVersionJob::class, 'outcome' => 'done', 'before' => fn () => Cache::put('coolify:versions', ['traefik' => ['v3.6' => '3.6.99']], 600), 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('3.6.99')],
        'starts nothing without versions' => ['job' => CheckTraefikVersionJob::class, 'outcome' => 'done', 'before' => fn () => Cache::put('coolify:versions', ['sentinel' => ['version' => '1.0.0']], 600)],

        'finds a newer release line' => $check(0, $version('3.6.1'), ['check' => $notifies('minor_upgrade')]),
        'finds a newer patch as a non-root user' => $check(1, $version('3.10.0'), ['check' => $notifies('patch_update')]),
        'accepts the newest version' => $check(0, $version('3.10.1'), ['check' => $silent]),
        'tells about a newer line after an unknown one' => $check(0, $version('3.5.0')),
        'accepts an unknown newer line' => $check(0, $version('4.0.0')),
        'does not tell twice about a patch' => $check(0, $version('3.10.0'), ['before' => $info(0, $old), 'check' => $silent]),
        'tells about the next patch' => $check(0, $version('3.10.0'), ['before' => $info(0, ['latest' => '3.10.0'] + $old), 'check' => $notifies('patch_update')]),
        'does not tell twice about a release line' => $check(0, $version('3.6.3'), ['before' => $info(0, ['type' => 'minor_upgrade', 'upgrade_target' => 'v3.10'] + $old), 'check' => $silent]),
        'tells about the next release line' => $check(0, $version('3.6.3'), ['before' => $info(0, ['type' => 'minor_upgrade', 'upgrade_target' => 'v3.7'] + $old), 'check' => $notifies('minor_upgrade')]),
        'reads the version from the label' => $check(0, $image('traefik:v3', [['match' => 'image.version', 'stdout' => "v3.6.2\n"]])),
        'reads the version from the tag' => $check(0, $image('docker.io/library/Traefik:v3.6.4')),
        'does not compare a tag without a patch' => $check(0, $image('traefik:v3.6')),
        'does not compare the latest tag' => $check(0, $version('3.6.1', 'traefik:latest')),
        'does not compare without an image' => $check(0, $version('3.6.1', '')),
        'forgets the version of a missing container' => $check(0),
        'forgets the version of a stopped proxy' => $check(2, [], ['before' => $info(2, $old)]),
        'forgets the version of another proxy' => $check(3),
        'changes nothing without old data' => $check(2),
        'does not run without its server' => $check(99, [], ['outcome' => 'failed', 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['queued'])->toBe([])]),
    ],
];
