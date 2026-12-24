<?php

use App\Actions\Proxy\StartProxy;
use App\Jobs\RefreshDefaultRedirectJob;
use App\Jobs\RestartProxyJob;
use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Models\Team;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/*
 * The jobs that start, restart and refresh a proxy. Server 0 has Traefik and resources, 1 has Caddy and a non-root
 * user, 2 is a swarm manager, 3 has no proxy, and 4 uses NGINX.
 */
$server = fn (int $id, array $more = []): array => ['server' => ['model' => 'Server', 'id' => $id], ...$more];
$proxy = fn (int $id, array $values): Closure => function () use ($id, $values) {
    $server = Server::findOrFail($id);
    foreach ($values as $key => $value) {
        $server->proxy->set($key, $value);
    }
    $server->saveQuietly();
};
$settings = fn (int $id, array $values): Closure => fn () => DB::table('server_settings')->where('server_id', $id)->update($values);
$run = fn (string $job, string $outcome, array $args, array $more = []): array => $more + [
    'job' => $job, 'args' => $args, 'outcome' => $outcome,
    'cache' => array_merge(...array_map(fn (int $id): array => ["proxy-transition:server-$id", "server:$id:traefik:dashboard_available"], range(0, 4))),
];
$restart = fn (string $outcome, int $id, array $more = []): array => $run(RestartProxyJob::class, $outcome, $server($id), $more);
$start = fn (string $outcome, int $id, array $more = [], array $args = []): array => $run(StartProxy::class, $outcome, $server($id, $args), $more);
$refresh = fn (string $outcome, int $id, array $more = [], array $args = []): array => $run(RefreshDefaultRedirectJob::class, $outcome, $server($id, $args), $more);
$compose = fn (string $service, string $more = ''): string => "services:\n  $service:\n    container_name: coolify-proxy\n    image: example\n$more";
$legacy = "# mine\nservices:\n  web:\n    labels:\n      - traefik.enable=true\n  'traefik': # proxy\n    container_name: coolify-proxy\n    labels:\n      - 'traefik.enable=true'\n      - traefik.http.routers.traefik.entrypoints=http\n      - \"traefik.http.routers.traefik.service=api@internal\"\n"
    ."      - traefik.http.services.traefik.loadbalancer.server.port=8080 \n      - coolify.managed=true\n    command:\n      - '--api.dashboard=true'\n      - '--api.insecure=true'\nnetworks: {}\n";
$written = fn (array $result): string => json_encode($result['rows'], JSON_UNESCAPED_SLASHES);

return [
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        $team = Team::factory()->create(['id' => 0]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach (['TRAEFIK', 'CADDY', 'TRAEFIK', 'NONE', 'NGINX'] as $id => $type) {
            $server = Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 0, 'user' => $id === 1 ? 'deploy' : 'root', 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
            foreach (['type' => $type, 'status' => 'running', 'unknown_host_status' => 404, 'redirect_enabled' => true] as $name => $value) {
                $server->proxy->set($name, $value);
            }
            $server->saveQuietly();
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        DB::table('server_settings')->where('server_id', 1)->update(['docker_version' => '28.1.0']);
        DB::table('server_settings')->where('server_id', 2)->update(['is_swarm_manager' => true]);
        SwarmDocker::query()->create(['uuid' => 'overlay', 'name' => 'overlay', 'network' => 'overlay', 'server_id' => 2]);
        $environment = Environment::where('project_id', Project::factory()->create(['team_id' => 0])->id)->firstOrFail();
        $destination = StandaloneDocker::where('server_id', 0)->first() ?? StandaloneDocker::create(['uuid' => 'docker-0', 'name' => 'coolify', 'network' => 'coolify', 'server_id' => 0]);
        StandaloneDocker::create(['uuid' => 'docker-extra', 'name' => 'extra', 'network' => 'extra', 'server_id' => 0]);
        $location = ['environment_id' => $environment->id, 'destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass()];
        foreach (['stack' => "services:\n  web:\n    image: nginx\nnetworks:\n  shared:\n    external: true\n  other:\n    external: 'yes'\n    name: named\n  own: {}\n  bad:\n    external: true\n    name: 'a b'\n", 'hosted' => "services:\n  web:\n    image: nginx\n    network_mode: host\n"] as $uuid => $compose) {
            Service::factory()->create($location + ['uuid' => $uuid, 'server_id' => 0, 'docker_compose_raw' => $compose]);
        }
        $application = Application::factory()->create($location + ['uuid' => 'compose-app', 'build_pack' => 'dockercompose']);
        Application::factory()->create($location + ['uuid' => 'plain-app', 'fqdn' => 'https://plain.example.com']);
        foreach ([1 => 'running:healthy', 2 => 'exited'] as $number => $status) {
            ApplicationPreview::forceCreate(['uuid' => "preview-$number", 'application_id' => $application->id, 'pull_request_id' => $number, 'pull_request_html_url' => 'https://example.com', 'status' => $status]);
        }
    },

    'cases' => [
        'restarts Traefik with a new default file' => $restart('done', 0, ['check' => fn (array $result) => expect($written($result))->toContain('traefik:v3.8')->toContain('restarting')]),
        'restarts Caddy as a non-root user' => $restart('done', 1, ['check' => fn (array $result) => expect($written($result))->toContain('caddy-docker-proxy')]),
        'restarts the proxy of a swarm' => $restart('done', 2),
        'writes a file for a server without a proxy' => $restart('done', 3),
        'has no default file for NGINX' => $restart('failed', 4),
        'reads the file of an older server' => $restart('done', 0, ['ssh' => [['match' => 'head -c', 'stdout' => $compose('traefik')]]]),
        'refuses a large file' => $restart('failed', 0, ['ssh' => [['match' => 'head -c', 'stdout' => '__COOLIFY_PROXY_CONFIG_TOO_LARGE__']]]),
        'refuses an invalid file on the server' => $restart('failed', 0, ['ssh' => [['match' => 'head -c', 'stdout' => $compose('traefik', "    ports: 80\n")]]]),
        'replaces the file of another proxy type' => $restart('done', 1, ['before' => $proxy(1, ['last_saved_proxy_configuration' => $compose('traefik'), 'last_saved_settings' => str_repeat('a', 32)])]),
        'keeps a saved file and its applied time' => $restart('done', 0, ['before' => $proxy(0, ['last_saved_proxy_configuration' => $compose('traefik'), 'last_saved_settings' => md5(base64_encode($compose('traefik'))), 'last_applied_settings' => md5(base64_encode($compose('traefik'))), 'force_stop' => true])]),
        'removes the old dashboard labels' => $restart('done', 0, ['before' => $proxy(0, ['last_saved_proxy_configuration' => $legacy, 'last_saved_settings' => md5(base64_encode($legacy))]), 'check' => fn (array $result) => expect($written($result))->toContain('traefik.enable=false')]),
        'keeps changed dashboard labels' => $restart('done', 0, ['before' => $proxy(0, ['last_saved_proxy_configuration' => $changed = str_replace('=8080 ', '=9090', $legacy), 'last_saved_settings' => md5(base64_encode($changed))])]),
        'refuses a saved file with invalid ports' => $restart('failed', 0, ['before' => $proxy(0, ['last_saved_proxy_configuration' => $compose('traefik', "    ports: [a]\n")])]),
        'reports a wrong container name' => $restart('failed', 0, ['before' => $proxy(0, ['last_saved_proxy_configuration' => "services:\n  traefik:\n    container_name: web\n"])]),
        'reports a failed write' => $restart('failed', 0, ['ssh' => [['match' => '| tee', 'exit_code' => 1, 'stderr' => 'read-only file system']]]),
        'adds the access log for traffic analytics' => $restart('done', 0, ['before' => $settings(0, ['is_traffic_analytics_enabled' => true])]),
        'gives back the access log flags of the user' => $restart('done', 0, ['before' => $proxy(0, ['traffic_analytics_user_accesslog_commands' => ['--accesslog=true', '--accesslog.format=common']])]),
        'mounts the traffic log of Caddy' => $restart('done', 1, ['before' => $settings(1, ['is_traffic_analytics_enabled' => true])]),
        'leaves maintenance pages to PHP' => $restart('done', 0, ['before' => fn () => DB::table('applications')->where('uuid', 'plain-app')->update(['is_maintenance_enabled' => true, 'maintenance_page' => 'x']), 'runtimes' => ['go'], 'check' => function (array $result) {
            expect($result['rows'])->toBe([])->and($result['outside']['ssh'])->toBe([])->and($result['queued'])->toHaveCount(1)->and($result['queued'][0]['class'])->toBe(RestartProxyJob::class);
        }]),
        'does not run without its server' => $restart('failed', 99, ['runtimes' => ['go'], 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])->and($result['queued'])->toBe([])]),

        'starts Traefik' => $start('done', 0),
        'starts Caddy again after a stop' => $start('done', 1, ['before' => $proxy(1, ['force_stop' => true])], ['force' => true, 'restarting' => true]),
        'does not start a stopped proxy' => $start('done', 1, ['before' => $proxy(1, ['force_stop' => true])]),
        'does not start a proxy on a build server' => $start('done', 0, ['before' => $settings(0, ['server_role' => 'build'])]),
        'does not start without a proxy type' => $start('done', 3),
        'fails to start with a wrong name' => $start('failed', 0, ['before' => $proxy(0, ['last_saved_proxy_configuration' => "services:\n  traefik:\n    container_name: web\n"])]),

        'refreshes the catch-all of Traefik' => $refresh('done', 0, ['before' => fn () => Cache::put('default-redirect-refresh:server-0:abc', true, 600), 'cache' => ['default-redirect-refresh:server-0:abc']], ['claimedHash' => 'abc']),
        'refreshes the catch-all of Caddy' => $refresh('done', 1),
        'keeps the claim after a failure' => $refresh('failed', 1, ['before' => fn () => Cache::put('default-redirect-refresh:server-1:abc', true, 600), 'cache' => ['default-redirect-refresh:server-1:abc'], 'ssh' => [['match' => 'caddy reload', 'exit_code' => 1, 'stderr' => 'invalid']]], ['claimedHash' => 'abc']),
        'does not refresh a stopped proxy' => $refresh('done', 0, ['before' => $proxy(0, ['status' => 'exited'])]),
        'does not refresh a proxy that must stop' => $refresh('done', 0, ['before' => $proxy(0, ['force_stop' => true])]),
        'does not refresh during a restart' => $refresh('done', 0, ['before' => fn () => Cache::put('proxy-transition:server-0', true, 60)]),
        'does not refresh another proxy' => $refresh('done', 4),
        'does not refresh an unreachable server' => $refresh('done', 0, ['before' => $settings(0, ['is_reachable' => false])]),
    ],
];
