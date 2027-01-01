<?php

use App\Actions\Proxy\StartProxy;
use App\Actions\Proxy\StopProxy;
use App\Events\ProxyStatusChanged;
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
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Models\Team;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/*
 * The jobs that start, stop, restart and refresh a proxy, and the listener of its events. Server 0 has Traefik and resources, 1 has Caddy and a non-root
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
$stop = fn (string $outcome, int $id, array $more = [], array $args = []): array => $run(StopProxy::class, $outcome, $server($id, $args), $more + ['before' => function () use ($id) {
    Cache::put("server:$id:traefik:dashboard_available", true, 600);
}]);
// The listener of the event.
$announced = fn (string $outcome, int $id, array $more = [], ?int $team = 0): array => $run(ProxyStatusChanged::class, $outcome, ['data' => ['server_id' => $id, 'team_id' => $team]], $more + ['env' => ['COOLIFY_GO_JOBS' => 'Events'], 'before' => function () use ($id) {
    Cache::put("proxy-transition:server-$id", true, 300);
}]);
// A development instance, whose testing host uses the Docker daemon of the machine.
$local = fn (Closure $before): array => ['env' => ['APP_ENV' => 'local'], 'before' => function () use ($before) {
    config(['app.env' => 'local']);
    $before();
}];
$testing = fn (int $id) => DB::table('servers')->where('id', $id)->update(['ip' => Server::DEV_TESTING_HOST_IP]);
$state = fn (string $state): array => ['match' => 'docker inspect --format \'{{json .}}\'', 'stdout' => json_encode(['State' => ['Status' => $state]])];
$maintain = function (): void {
    DB::table('applications')->update(['is_maintenance_enabled' => true]);
    DB::table('applications')->where('uuid', 'plain-app')->update(['maintenance_page' => "<h1>It's down</h1>"]);
    DB::table('services')->update(['is_maintenance_enabled' => true]);
    ServiceApplication::forceCreate(['service_id' => Service::where('uuid', 'stack')->value('id'), 'uuid' => 'stack-web', 'name' => 'web', 'fqdn' => 'https://stack.example.com/shop,http://b.example.com:81']);
};
$compose = fn (string $service, string $more = ''): string => "services:\n  $service:\n    container_name: coolify-proxy\n    image: example\n$more";
$legacy = "# mine\nservices:\n  web:\n    labels:\n      - traefik.enable=true\n  'traefik': # proxy\n    container_name: coolify-proxy\n    labels:\n      - 'traefik.enable=true'\n      - traefik.http.routers.traefik.entrypoints=http\n      - \"traefik.http.routers.traefik.service=api@internal\"\n"
    ."      - traefik.http.services.traefik.loadbalancer.server.port=8080 \n      - coolify.managed=true\n    command:\n      - '--api.dashboard=true'\n      - '--api.insecure=true'\nnetworks: {}\n";
$written = fn (array $result): string => json_encode($result['rows'], JSON_UNESCAPED_SLASHES);

return [
    // These jobs must change nothing.
    'idle' => [
        'does not start a stopped proxy',
        'does not start a proxy on a build server',
        'does not start without a proxy type',
        'does not start a stopped proxy and does not wait',
        'does not refresh a stopped proxy',
        'does not refresh a proxy that must stop',
        'does not refresh another proxy',
        'does not refresh an unreachable server',
    ],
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
        'restarts Traefik with resources in maintenance mode' => $restart('done', 0, ['before' => $maintain]),
        'restarts Caddy with resources in maintenance mode' => $restart('done', 0, ['before' => function () use ($maintain, $proxy) {
            $maintain();
            $proxy(0, ['type' => 'CADDY'])();
        }]),
        'restarts the proxy of a swarm worker' => $restart('done', 2, ['before' => $settings(2, ['is_swarm_manager' => false, 'is_swarm_worker' => true])]),
        'restarts the proxy of a swarm worker without a network' => $restart('done', 2, ['before' => function () use ($settings) {
            $settings(2, ['is_swarm_manager' => false, 'is_swarm_worker' => true])();
            DB::table('swarm_dockers')->delete();
        }]),
        ...array_map(fn (Closure $state): array => $restart('done', 0, ['before' => function () use ($state) {
            DB::table('standalone_dockers')->where('server_id', 0)->where('network', '<>', 'coolify')->delete();
            DB::table('standalone_dockers')->where('server_id', 0)->update(['network' => 'host']);
            $state();
        }]), [
            'joins no network of a stopped resource' => fn () => DB::table('application_previews')->update(['status' => 'exited']),
            'joins the network of a running preview' => fn () => null,
            'joins the networks of a running service' => function () {
                DB::table('application_previews')->update(['status' => 'exited']);
                ServiceApplication::forceCreate(['service_id' => Service::where('uuid', 'stack')->value('id'), 'uuid' => 'stack-web', 'name' => 'web', 'status' => 'running (healthy)']);
            },
            'joins the network of a running application' => function () {
                DB::table('application_previews')->update(['status' => 'exited']);
                DB::table('applications')->where('uuid', 'compose-app')->update(['status' => 'running:healthy']);
            },
        ]),
        'does not restart without a proxy type' => $restart('failed', 0, ['before' => fn () => DB::table('servers')->where('id', 0)->update(['proxy' => '{"status":"running"}'])]),
        'does not restart a saved file without a proxy type' => $restart('failed', 0, ['before' => fn () => DB::table('servers')->where('id', 0)->update(['proxy' => json_encode(['last_saved_proxy_configuration' => $compose('traefik')])])]),
        'does not run without its server' => $restart('failed', 99, ['runtimes' => ['go'], 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])->and($result['queued'])->toBe([])]),

        'starts Traefik' => $start('done', 0),
        'starts Caddy again after a stop' => $start('done', 1, ['before' => $proxy(1, ['force_stop' => true])], ['force' => true, 'restarting' => true]),
        'does not start a stopped proxy' => $start('done', 1, ['before' => $proxy(1, ['force_stop' => true])]),
        'does not start a proxy on a build server' => $start('done', 0, ['before' => $settings(0, ['server_role' => 'build'])]),
        'does not start without a proxy type' => $start('done', 3),
        'fails to start with a wrong name' => $start('failed', 0, ['before' => $proxy(0, ['last_saved_proxy_configuration' => "services:\n  traefik:\n    container_name: web\n"])]),
        'starts Traefik and waits for it' => $start('done', 0, [], ['async' => false]),
        'starts Caddy as a non-root user and waits for it' => $start('done', 1, [], ['async' => false, 'restarting' => true]),
        'starts the proxy of a swarm and waits for it' => $start('done', 2, [], ['async' => false]),
        'reports a proxy that does not start' => $start('failed', 0, ['ssh' => [['match' => 'up -d --wait', 'exit_code' => 1, 'stderr' => 'port is already allocated']]], ['async' => false]),
        'does not start a stopped proxy and does not wait' => $start('done', 1, ['before' => $proxy(1, ['force_stop' => true])], ['async' => false]),

        'stops Traefik' => $stop('done', 0),
        'stops Caddy as a non-root user' => $stop('done', 1, [], ['forceStop' => false, 'timeout' => 5]),
        'stops the proxy of a swarm' => $stop('done', 2),
        'stops the proxy for a restart' => $stop('done', 0, [], ['restarting' => true]),
        'stops a proxy on a server that refuses' => $stop('done', 0, ['ssh' => [['match' => 'docker stop', 'exit_code' => 1, 'stderr' => 'permission denied']]]),
        'stops a proxy without a type' => $stop('done', 3),

        'stores a running Traefik' => $announced('done', 0, ['ssh' => [$state('running')], 'before' => $proxy(0, ['force_stop' => true])]),
        'stores a running Traefik with resources in maintenance mode' => $announced('done', 0, ['ssh' => [$state('running')], 'before' => $maintain]),
        'stores a running Caddy as a non-root user' => $announced('done', 1, ['ssh' => [$state('running')]]),
        'stores a running NGINX' => $announced('done', 4, ['ssh' => [$state('running')]]),
        'stores a running Traefik without the published versions' => $announced('done', 0, ['ssh' => [$state('running')], 'before' => fn () => Cache::put('coolify:versions', ['coolify' => []], 60)]),
        'stores the proxy of a swarm' => $announced('done', 2, ['ssh' => [['match' => 'docker service ls', 'stdout' => '{"Name":"coolify-proxy_traefik","Replicas":"1/1"}']]]),
        'stores a proxy of a swarm that starts' => $announced('done', 2, ['ssh' => [['match' => 'docker service ls', 'stdout' => '{"Name":"coolify-proxy_traefik","Replicas":"0/1"}']]]),
        'stores a proxy that is gone' => $announced('done', 0),
        'removes a proxy that was only created' => $announced('done', 1, ['ssh' => [$state('created')]]),
        'keeps the state when a dynamic file cannot be written' => $announced('failed', 0, ['ssh' => [$state('running'), ['match' => 'default_redirect_', 'exit_code' => 1, 'stderr' => 'read-only file system']]]),
        'ignores a change of another team' => $announced('done', 0, [], 5),
        'ignores a change without a team' => $announced('done', 0, [], null),

        'restarts Traefik in development' => $restart('done', 0, $local(fn () => $settings(0, ['is_traffic_analytics_enabled' => true])()) + ['check' => fn (array $result) => expect($written($result))->toContain('--api.insecure=true')]),
        'restarts Traefik on the testing host' => $restart('done', 0, $local(fn () => [$settings(0, ['is_traffic_analytics_enabled' => true])(), $testing(0)]) + ['check' => fn (array $result) => expect($written($result))->toContain('/var/lib/docker/volumes/')]),
        'restarts Caddy on the testing host' => $restart('done', 1, $local(fn () => [$settings(1, ['is_traffic_analytics_enabled' => true])(), $testing(1)]) + ['check' => fn (array $result) => expect($written($result))->toContain('/var/lib/docker/volumes/')]),

        'refreshes the catch-all of Traefik' => $refresh('done', 0, ['before' => fn () => Cache::put('default-redirect-refresh:server-0:abc', true, 600), 'cache' => ['default-redirect-refresh:server-0:abc']], ['claimedHash' => 'abc']),
        'keeps the newer claim of a refresh' => $refresh('done', 0, ['before' => function () {
            Cache::put('default-redirect-refresh:server-0:abc', true, 600);
            Cache::put('default-redirect-refresh:server-0:new', true, 600);
        }, 'cache' => ['default-redirect-refresh:server-0:abc', 'default-redirect-refresh:server-0:new'], 'check' => fn (array $result) => expect($result['cache']['default-redirect-refresh:server-0:new'][0])->toBeTrue()], ['claimedHash' => 'abc']),
        'refreshes the catch-all of Caddy' => $refresh('done', 1),
        'keeps the claim after a failure' => $refresh('failed', 1, ['before' => fn () => Cache::put('default-redirect-refresh:server-1:abc', true, 600), 'cache' => ['default-redirect-refresh:server-1:abc'], 'ssh' => [['match' => 'caddy reload', 'exit_code' => 1, 'stderr' => 'invalid']]], ['claimedHash' => 'abc']),
        'does not refresh a stopped proxy' => $refresh('done', 0, ['before' => $proxy(0, ['status' => 'exited'])]),
        'does not refresh a proxy that must stop' => $refresh('done', 0, ['before' => $proxy(0, ['force_stop' => true])]),
        'does not refresh during a restart' => $refresh('done', 0, ['before' => fn () => Cache::put('proxy-transition:server-0', true, 60)]),
        'does not refresh another proxy' => $refresh('done', 4),
        'does not refresh an unreachable server' => $refresh('done', 0, ['before' => $settings(0, ['is_reachable' => false])]),
    ],
];
