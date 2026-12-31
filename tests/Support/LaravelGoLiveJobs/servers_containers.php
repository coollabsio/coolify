<?php

use App\Actions\Application\StopApplication;
use App\Actions\Docker\GetContainersStatus;
use App\Jobs\NotifyResourceStoppedJob;
use App\Jobs\PushServerUpdateJob;
use App\Jobs\ServerCheckJob;
use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\NotificationThrottle;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\Team;
use App\Notifications\Server\HighDiskUsage;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/*
 * The status of the resources on a server, from the containers that Sentinel or Docker lists.
 * Server 1 has all resources and a non-root user. Server 2 runs a second copy of application 3.
 */

$labels = fn (array $more): array => ['coolify.managed' => 'true', ...$more];
$application = fn (int $id, string $service, array $more = []): array => $labels(['coolify.applicationId' => "$id", 'coolify.applicationUuid' => "app-$id", 'coolify.pullRequestId' => '0', 'com.docker.compose.service' => $service, ...$more]);
$part = fn (string $type, string $uuid, string $service, array $more = []): array => $labels(['coolify.serviceId' => '1', 'coolify.serviceUuid' => 'service-1', 'coolify.type' => 'service', 'coolify.service.subType' => $type, 'coolify.service.subUuid' => $uuid, 'com.docker.compose.service' => $service, ...$more]);
$database = fn (string $uuid): array => $labels(['coolify.databaseId' => '1', 'coolify.type' => 'database', 'com.docker.compose.service' => $uuid]);

/** One container of a report. */
$sentinel = fn (string $name, array $labels, string $state = 'running', ?string $health = 'healthy', mixed $restarts = 0): array => ['name' => $name, 'state' => $state, 'health_status' => $health, 'restart_count' => $restarts, 'labels' => $labels];
$proxy = $sentinel('coolify-proxy', $labels(['coolify.proxy' => 'true']));
$tcp = fn (string $uuid, string $version = '3', string $state = 'running'): array => $sentinel("$uuid-proxy", ['coolify.databaseProxyConfigVersion' => $version], $state);

/** All containers of server 1 as they should be. A null removes one. */
$all = fn (array $changes = []): array => array_values(array_filter([
    'proxy' => $proxy,
    'app-1' => $sentinel('app-1-x', $application(1, 'app-1-x')),
    'web' => $sentinel('web-app-2', $application(2, 'web')),
    'db' => $sentinel('db-app-2', $application(2, 'db')),
    'migrate' => $sentinel('migrate-app-2', $application(2, 'migrate'), 'exited', null),
    'app-3' => $sentinel('app-3-x', $application(3, 'app-3-x')),
    'preview' => $sentinel('app-1-pr-7', $application(1, 'app-1-pr-7', ['coolify.pullRequestId' => '7'])),
    'api' => $sentinel('api-service-1', $part('application', 'part-api', 'api')),
    'job' => $sentinel('job-service-1', $part('application', 'part-job', 'job'), 'exited', null),
    'service-db' => $sentinel('service-db-service-1', $part('database', 'part-db', 'service-db')),
    'postgres' => $sentinel('postgres-1', $database('postgres-1')),
    'postgres-proxy' => $tcp('postgres-1'),
    'redis' => $sentinel('redis-1', $database('redis-1')),
    ...$changes,
]));

$refs = fn (array $result): array => array_map(fn (array $job): string => class_basename($job['class']).' '.implode(' ', array_map(fn ($arg) => is_array($arg) ? json_encode($arg) : (string) $arg, $job['args'])), $result['queued']);

/**
 * PHP queues StopApplication with named arguments. It also reads the parts of a service without their domain, so its
 * notification has none. The Go worker sends the domain. An intended difference: PHP sets a new updated_at for each
 * application of the report, and Go only for an application that changes.
 */
$sameJobs = function (array $result): array {
    if (isset($result['rows']['applications']['changed'])) {
        $result['rows']['applications']['changed'] = array_filter($result['rows']['applications']['changed'], fn (array $columns): bool => array_keys($columns) !== ['updated_at']);
        $result['rows'] = array_filter(array_map(array_filter(...), $result['rows']));
    }
    foreach ($result['queued'] as &$job) {
        if ($job['class'] === StopApplication::class && isset($job['args']['application'])) {
            $job['args'] = array_map(fn (string $name) => $job['args'][$name], ['application', 'previewDeployments', 'dockerCleanup', 'resetRestartCount', 'removeContainers']);
        }
        array_walk_recursive($job, function (mixed &$value, string|int $key): void {
            $value = $key === 'fqdn' ? null : $value;
        });
    }

    return $result;
};

$push = fn (array $containers, array $case = []): array => [
    ...$case,
    'job' => PushServerUpdateJob::class,
    'args' => ['server' => ['model' => 'Server', 'id' => $case['server'] ?? 1], 'data' => ($case['data'] ?? []) + ['containers' => $containers]],
    'outcome' => $case['outcome'] ?? 'done',
    'normalize' => $sameJobs,
    'cache' => ['storage-check:1', 'storage-high:1', 'default-redirect-check:server-1', 'database-proxy-refresh:postgres-1', 'log-drain-refresh:server-1', ...$case['cache'] ?? []],
    'before' => function () use ($case) {
        Cache::flush();
        ($case['before'] ?? fn () => null)();
    },
];
$usage = fn (mixed $percentage): array => ['filesystem_usage_root' => ['used_percentage' => $percentage]];
$partial = ['snapshot' => ['complete' => false]];
$proxyOf = function (array $values, int $server = 1): void {
    $model = Server::find($server);
    foreach ($values as $key => $value) {
        $model->proxy->set($key, $value);
    }
    $model->saveQuietly();
};
$inspect = fn (string $state, ?string $health = null, array $labels = []): string => json_encode(['State' => ['Status' => $state] + ($health ? ['Health' => ['Status' => $health]] : []), 'Config' => ['Labels' => (object) $labels]]);
$replica = fn (string ...$containers): array => [['match' => 'app-3', 'stdout' => implode("\n", $containers)]];

/** The same containers in the format of docker inspect. */
$inspected = fn (array $containers): array => array_map(fn (array $c): array => [
    'Name' => '/'.$c['name'], 'RestartCount' => (int) $c['restart_count'], 'Config' => ['Labels' => (object) $c['labels']],
    'State' => ['Status' => $c['state']] + ($c['health_status'] === null ? [] : ['Health' => ['Status' => $c['health_status']]]),
], $containers);
$lines = fn (array $values): string => implode("\n", array_map(json_encode(...), $values));
$check = fn (array $containers, array $case = [], string $job = ServerCheckJob::class): array => [
    ...$case,
    'job' => $job,
    'args' => ['server' => ['model' => 'Server', 'id' => $case['server'] ?? 1]],
    'outcome' => $case['outcome'] ?? 'done',
    'normalize' => $sameJobs,
    'cache' => ['default-redirect-check:server-1', 'database-proxy-refresh:postgres-1', 'database-proxy-refresh:part-db', 'log-drain-refresh:server-1', ...$case['cache'] ?? []],
    'ssh' => [...$case['ssh'] ?? [], ['match' => 'docker container ls -aq', 'stdout' => $lines($inspected($containers))], ...$replica($inspect('running', 'healthy'))],
    'before' => function () use ($case) {
        Cache::flush();
        ($case['before'] ?? fn () => null)();
    },
];
$docker = fn (array $containers, array $case = []): array => $check($containers, $case, GetContainersStatus::class);
$service = fn (string $name, array $labels, string $id = 'x'): array => ['ID' => $id, 'Spec' => ['Name' => $name, 'Labels' => (object) $labels]];
// A proxy with a saved file and a free port.
$free = ['match' => 'port_conflict', 'stdout' => "port_free\n"];
$saved = fn () => $proxyOf(['last_saved_proxy_configuration' => "services:\n  traefik:\n    container_name: coolify-proxy\n    image: traefik:v3.8\n    ports:\n      - \"80:80\"\n"]);
$swarm = function () {
    DB::table('server_settings')->where('server_id', 1)->update(['is_swarm_manager' => true]);
};

return [
    // These jobs must change nothing.
    'idle' => [
        'report: an empty partial list',
        'check: a server that is not usable',
        'check: a build server',
        'containers: skips a server that is not usable',
        'check: an unreachable Coolify host',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        $team = Team::factory()->create(['id' => 0]);
        $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root', 'status_change_webhook_notifications' => true]);
        $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => 0])->id]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach ([0 => 'root', 1 => 'deploy', 2 => 'root'] as $id => $user) {
            $server = Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server $id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
            $server->proxy->set('type', 'TRAEFIK');
            $server->proxy->set('status', 'running');
            $server->proxy->set('unknown_host_status', null);
            $server->saveQuietly();
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'server_role' => 'deployment']);
        $docker = fn (int $server): int => StandaloneDocker::where('server_id', $server)->value('id');
        $place = ['environment_id' => $environment->id, 'destination_id' => $docker(1), 'destination_type' => StandaloneDocker::class];
        foreach ([1, 2, 3, 4] as $id) {
            Application::factory()->create(['id' => $id, 'uuid' => "app-$id", 'name' => "app $id", 'fqdn' => "https://App$id.example.com,http://www.app$id.example.com:3000/path", 'max_restart_count' => 5, ...$place]);
        }
        DB::table('applications')->update(['status' => 'running:healthy', 'container_present' => true]);
        DB::table('applications')->where('id', 4)->update(['status' => 'exited:unhealthy', 'container_present' => false]);
        DB::table('applications')->where('id', 2)->update([
            'build_pack' => 'dockercompose', 'fqdn' => null, 'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://shop.example.com'], 'db' => ['domain' => null]]),
            'docker_compose_raw' => "services:\n  web:\n    image: nginx\n  db:\n    image: postgres\n  migrate:\n    image: nginx\n    restart: no\n",
        ]);
        DB::table('additional_destinations')->insert(['application_id' => 3, 'server_id' => 2, 'standalone_docker_id' => $docker(2), 'status' => 'running:healthy']);
        ApplicationPreview::forceCreate(['id' => 7, 'uuid' => 'preview-7', 'application_id' => 1, 'pull_request_id' => 7, 'pull_request_html_url' => 'https://example.com', 'status' => 'running:healthy', 'max_restart_count' => 5]);

        $service = Service::factory()->create(['id' => 1, 'uuid' => 'service-1', 'server_id' => 1, 'docker_compose_raw' => "services:\n  api:\n    image: nginx\n  job:\n    image: nginx\n    exclude_from_hc: true\n  service-db:\n    image: postgres\n", ...$place]);
        ServiceApplication::forceCreate(['id' => 1, 'service_id' => $service->id, 'uuid' => 'part-api', 'name' => 'api', 'fqdn' => 'https://api.example.com', 'status' => 'running:healthy', 'max_restart_count' => 5]);
        ServiceApplication::forceCreate(['id' => 2, 'service_id' => $service->id, 'uuid' => 'part-job', 'name' => 'job', 'status' => 'exited', 'max_restart_count' => 5]);
        ServiceDatabase::forceCreate(['id' => 1, 'service_id' => $service->id, 'uuid' => 'part-db', 'name' => 'service-db', 'status' => 'running:healthy']);
        DB::table('service_databases')->insert(['id' => 2, 'application_id' => 2, 'uuid' => 'app-db', 'name' => 'db', 'status' => 'running:healthy', 'created_at' => now(), 'updated_at' => now()]);
        StandalonePostgresql::forceCreate(['id' => 1, 'uuid' => 'postgres-1', 'name' => 'postgres 1', 'postgres_password' => 'p', 'status' => 'running:healthy', 'is_public' => true, 'public_port' => 5433, ...$place]);
        StandaloneRedis::forceCreate(['id' => 1, 'uuid' => 'redis-1', 'name' => 'redis 1', 'status' => 'running:healthy', ...$place]);
    },

    'cases' => [
        'report: changes nothing when all containers run' => $push($all(), [
            'check' => fn (array $result) => expect($refs($result))->toHaveCount(1),
        ]),
        'report: saves each new status' => $push($all([
            'app-1' => $sentinel('app-1-x', $application(1, 'app-1-x'), 'running', 'unhealthy'),
            'db' => $sentinel('db-app-2', $application(2, 'db'), 'restarting', null),
            'preview' => $sentinel('app-1-pr-7', $application(1, 'app-1-pr-7', ['coolify.pullRequestId' => '7']), 'running', 'starting'),
            'api' => $sentinel('api-service-1', $part('application', 'part-api', 'api'), 'restarting', null),
            'job' => $sentinel('job-service-1', $part('application', 'part-job', 'job')),
            'service-db' => $sentinel('service-db-service-1', $part('database', 'part-db', 'service-db'), 'paused', null),
            'redis' => $sentinel('redis-1', $database('redis-1'), 'created', null),
        ])),
        'report: a stopped container of a Compose application' => $push($all(['db' => $sentinel('db-app-2', $application(2, 'db'), 'exited', null)])),
        'report: only excluded containers are left' => $push($all(['web' => null, 'db' => null, 'migrate' => $sentinel('migrate-app-2', $application(2, 'migrate'))])),
        'report: a stopped excluded container is all that is left' => $push($all(['web' => null, 'db' => null])),
        'report: replicas of a Compose service' => $push($all([
            'db' => $sentinel('db-1', $application(2, 'db', ['com.docker.compose.container-number' => '1']), 'exited', null),
            'db2' => $sentinel('db-2', $application(2, 'db', ['com.docker.compose.container-number' => '2'])),
        ])),
        'report: no containers' => $push([], [
            'before' => fn () => $proxyOf(['type' => 'NONE']),
            'check' => fn (array $result) => expect(implode("\n", $refs($result)))->toContain('NotifyResourceStoppedJob', 'StopDatabaseProxy'),
        ]),
        'report: no notification for an expected stop' => $push($all(['app-1' => null, 'redis' => null, 'api' => null]), [
            'before' => function () {
                NotifyResourceStoppedJob::expectStop(Application::find(1));
                NotifyResourceStoppedJob::expectStop(StandaloneRedis::find(1));
            },
            'check' => fn (array $result) => expect(implode("\n", $refs($result)))->toContain('NotifyResourceStoppedJob ServiceApplication:1')->not->toContain('NotifyResourceStoppedJob Application:1'),
        ]),
        'report: a partial list marks nothing as exited' => $push([$sentinel('app-1-x', $application(1, 'app-1-x')), $sentinel('postgres-1', $database('postgres-1'), 'running', 'unhealthy', 4)], [
            'data' => $partial, 'before' => fn () => DB::table('applications')->update(['container_present' => false]),
        ]),
        'report: an empty partial list' => $push([], ['data' => $partial]),
        'report: no data' => ['data' => null, 'args' => ['server' => ['model' => 'Server', 'id' => 1], 'data' => null], 'outcome' => 'failed'] + $push([]),
        'report: finds containers without UUID labels' => $push([
            $proxy,
            $sentinel('app-1-x', $labels(['coolify.applicationId' => '99', 'com.docker.compose.project' => 'app-1', 'com.docker.compose.service' => 'x']), 'running', 'unhealthy'),
            $sentinel('web', $labels(['coolify.applicationId' => '99', 'com.docker.compose.project' => 'deployment', 'com.docker.compose.service' => 'web-app-2']), 'running', 'unhealthy'),
            $sentinel('other', $labels(['coolify.applicationId' => '1', 'coolify.applicationUuid' => 'elsewhere', 'com.docker.compose.service' => 'app-4']), 'running', 'healthy'),
            $sentinel('api', $labels(['coolify.serviceId' => '99', 'com.docker.compose.project' => 'service-1', 'coolify.service.subType' => 'application', 'coolify.service.subId' => '1', 'com.docker.compose.service' => 'renamed']), 'running', 'unhealthy'),
            // It was a database when it started.
            $sentinel('job', $part('database', 'old', 'job'), 'running', 'starting'),
            $sentinel('run', $application(4, 'app-4', ['com.docker.compose.oneoff' => 'True'])),
            $sentinel('unmanaged', ['com.docker.compose.service' => 'redis-1']),
        ]),
        'report: counts restarts' => $push($all([
            'app-1' => $sentinel('app-1-x', $application(1, 'app-1-x'), 'running', 'healthy', 3),
            'preview' => $sentinel('app-1-pr-7', $application(1, 'app-1-pr-7', ['coolify.pullRequestId' => '7']), 'running', 'healthy', '2'),
            'api' => $sentinel('api-service-1', $part('application', 'part-api', 'api'), 'running', 'healthy', 1),
            'service-db' => $sentinel('service-db-service-1', $part('database', 'part-db', 'service-db'), 'running', 'healthy', 9),
            'redis' => $sentinel('redis-1', $database('redis-1'), 'running', 'healthy', 2),
        ])),
        'report: stops resources that restart too often' => $push($all([
            'app-1' => $sentinel('app-1-x', $application(1, 'app-1-x'), 'restarting', null, 5),
            'preview' => $sentinel('app-1-pr-7', $application(1, 'app-1-pr-7', ['coolify.pullRequestId' => '7']), 'restarting', null, 6),
            'api' => $sentinel('api-service-1', $part('application', 'part-api', 'api'), 'restarting', null, 5),
        ]), ['check' => fn (array $result) => expect(implode("\n", $refs($result)))->toContain('StopApplicationPreview', 'StopServiceApplication', 'StopApplication Application:1', 'RestartLimitReached')]),
        'report: stops an application again that still restarts' => $push($all([
            'app-1' => $sentinel('app-1-x', $application(1, 'app-1-x'), 'running', null, 7),
        ]), [
            'before' => fn () => DB::table('applications')->where('id', 1)->update(['restart_limit_reached' => true, 'restart_count' => 7]),
            'check' => fn (array $result) => expect(implode("\n", $refs($result)))->toContain('StopApplication Application:1')->not->toContain('RestartLimitReached'),
        ]),
        'report: an application that the restart limit stopped' => $push($all([
            'app-1' => $sentinel('app-1-x', $application(1, 'app-1-x'), 'exited', null, 7),
            'api' => null,
        ]), ['before' => function () {
            DB::table('applications')->where('id', 1)->update(['restart_limit_reached' => true, 'restart_count' => 7, 'status' => 'exited:unhealthy']);
            DB::table('service_applications')->where('id', 1)->update(['restart_limit_reached' => true, 'restart_count' => 7]);
        }]),
        'report: starts a missing database proxy' => $push($all(['postgres-proxy' => $tcp('postgres-1', '3', 'exited')]), [
            'check' => fn (array $result) => expect(implode("\n", $refs($result)))->toContain('StartDatabaseProxy', 'ContainerRestarted'),
        ]),
        'report: replaces an old database proxy' => $push($all(['postgres-proxy' => $tcp('postgres-1', '2')])),
        'report: replaces an old database proxy once' => $push($all(['postgres-proxy' => $tcp('postgres-1', '2')]), ['before' => fn () => Cache::put('database-proxy-refresh:postgres-1', true, 60)]),
        'report: stops the proxy of a private database' => $push($all(['redis-proxy' => $tcp('redis-1')]), [
            'check' => fn (array $result) => expect(implode("\n", $refs($result)))->toContain('StopDatabaseProxy StandaloneRedis:1'),
        ]),
        'report: starts a missing log drain' => $push($all(), ['before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['logdrain_type' => 'axiom'])]),
        'report: replaces an old log drain' => $push($all(['drain' => $sentinel('coolify-log-drain', $labels(['coolify.logDrainConfigVersion' => '4']))]), ['before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['logdrain_type' => 'axiom'])]),
        'report: keeps a current log drain' => $push($all(['drain' => $sentinel('coolify-log-drain', $labels(['coolify.logDrainConfigVersion' => '5']))]), ['before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['logdrain_type' => 'axiom'])]),

        'report: the disk usage is high' => $push($all(), ['data' => $usage('85.5'), 'check' => fn (array $result) => expect($refs($result))->toContain('ServerStorageCheckJob 85.5 Server:1')]),
        'report: the disk usage is still high' => $push($all(), ['data' => $usage(85), 'before' => fn () => Cache::put('storage-check:1', 85, 100)]),
        'report: the disk usage is low again' => $push($all(), ['data' => $usage(75), 'before' => function () {
            Cache::put('storage-check:1', 85, 100);
            Cache::forever('storage-high:1', true);
            NotificationThrottle::claim(Server::find(1), HighDiskUsage::class);
        }]),
        'report: the disk usage is just below the limit' => $push($all(), ['data' => $usage(79.9), 'before' => fn () => Cache::forever('storage-high:1', true)]),
        'report: a build server has only a disk usage' => $push($all(), ['data' => $usage(90), 'before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['server_role' => 'build'])]),

        'report: an application on two servers' => $push($all(), ['ssh' => $replica($inspect('running', 'healthy'))]),
        'report: a replica on another server stopped' => $push($all(), ['ssh' => [['match' => 'app-3', 'sequence' => [['stdout' => ''], ['stdout' => $inspect('running', 'healthy')]]]]]),
        'report: replicas with other states' => $push($all(), [
            'before' => fn () => DB::table('applications')->where('id', 3)->update(['docker_compose_raw' => "services:\n  web:\n    restart: no\n"]),
            'ssh' => $replica($inspect('running', 'healthy'), $inspect('exited', null, ['com.docker.compose.service' => 'web'])),
        ]),
        'report: a replica on a server that is not usable' => $push($all(), [
            'before' => fn () => DB::table('server_settings')->where('server_id', 2)->update(['is_usable' => false]),
            'ssh' => $replica($inspect('running', 'starting')),
        ]),
        'report: the other server of an application' => $push([$proxy, $sentinel('app-3-x', $application(3, 'app-3-x'), 'running', 'unhealthy')], ['server' => 2, 'ssh' => $replica('no json')]),

        'report: the proxy runs again' => $push($all(), ['before' => fn () => $proxyOf(['status' => 'exited'])]),
        'report: the proxy changes now' => $push($all(['proxy' => null]), ['before' => function () use ($proxyOf) {
            $proxyOf(['status' => 'restarting']);
            Cache::put('proxy-transition:server-1', true, 60);
        }]),
        'report: the proxy is stopped by the user' => $push($all(['proxy' => null]), ['before' => fn () => $proxyOf(['force_stop' => true])]),
        'report: starts a missing proxy' => $push($all(['proxy' => null, 'app-1' => null]), ['ssh' => [$free], 'cache' => ['proxy-transition:server-1'], 'before' => $saved,
            'check' => fn (array $result) => expect(implode("\n", $refs($result)))->toContain('ContainerRestarted', 'ProxyStatusChanged')]),
        'report: a missing proxy finds its port in use' => $push($all(['proxy' => null]), ['ssh' => [['match' => 'port_conflict', 'stdout' => "port_conflict|LISTEN 0 511 0.0.0.0:80\n"]], 'before' => $saved,
            'check' => fn (array $result) => expect(implode("\n", $refs($result)))->not->toContain('ContainerRestarted')]),
        'report: a missing proxy cannot start' => $push($all(['proxy' => null]), ['ssh' => [$free, ['match' => 'up -d --wait', 'exit_code' => 1, 'stderr' => 'no such image']], 'before' => $saved,
            'check' => fn (array $result) => expect(implode("\n", $refs($result)))->not->toContain('ContainerRestarted')->toContain('ServiceChecked')]),
        'report: the server of a missing proxy is not usable' => $push($all(['proxy' => null]), ['before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['is_usable' => false])]),
        'report: the server has no proxy' => $push($all(['proxy' => null]), ['before' => fn () => $proxyOf(['type' => 'NONE'])]),
        ...collect([
            'Traefik answers 404' => ['unknown_host_status' => 404],
            'Traefik answers 503' => ['unknown_host_status' => 503],
            'Traefik redirects' => ['unknown_host_status' => 404, 'redirect_url' => 'https://example.com/a b'],
            'Traefik has no fallback' => ['unknown_host_status' => 404, 'redirect_enabled' => false],
            'Caddy answers 404' => ['unknown_host_status' => 404, 'type' => 'CADDY'],
            'Caddy answers 503' => ['unknown_host_status' => 503, 'type' => 'CADDY'],
            'Caddy redirects' => ['unknown_host_status' => 503, 'type' => 'CADDY', 'redirect_url' => 'https://example.com'],
        ])->mapWithKeys(fn (array $values, string $name): array => ["report: refreshes the fallback of the proxy: $name" => $push($all(), [
            'before' => fn () => $proxyOf($values),
            'check' => fn (array $result) => expect(implode("\n", $refs($result)))->toContain('RefreshDefaultRedirectJob'),
        ])])->all(),
        ...collect(['v2.11.0', 'v3.3.1', '3.5.0'])->mapWithKeys(fn (string $version): array => ["report: refreshes the fallback of Traefik $version" => $push($all(), [
            'before' => function () use ($proxyOf, $version) {
                $proxyOf(['unknown_host_status' => 404]);
                DB::table('servers')->where('id', 1)->update(['detected_traefik_version' => $version]);
                DB::table('server_settings')->where('server_id', 1)->update(['traefik_certificate_resolver' => $version === '3.5.0' ? 'none' : 'custom']);
            },
        ])])->all(),
        'report: keeps a current fallback' => $push($all(), [
            'before' => function () use ($proxyOf) {
                $proxyOf(['unknown_host_status' => 404]);
                $proxyOf(['default_redirect_hash' => md5(Server::find(1)->defaultRedirectConfiguration())]);
            },
            'check' => fn (array $result) => expect($refs($result))->toHaveCount(1),
        ]),

        'check: a server that works' => $check($all(), [
            'check' => fn (array $result) => expect(implode("\n", $refs($result)))->toContain('CheckAndStartSentinelJob', 'ServiceChecked')->not->toContain('StartDatabaseProxy'),
        ]),
        'check: the containers cannot be read' => $check([], ['before' => fn () => $proxyOf(['type' => 'NONE'])]),
        'check: one line is not JSON' => $check([], ['ssh' => [['match' => 'docker container ls -aq', 'stdout' => '{"Name":"/coolify-proxy"}'."\nWarning"]], 'before' => fn () => $proxyOf(['type' => 'NONE'])]),
        'check: only the proxy is left' => $check([$proxy]),
        'check: an unreachable server has no running resources' => $check($all(), [
            'before' => function () {
                DB::table('server_settings')->where('server_id', 1)->update(['is_reachable' => false]);
                DB::table('applications')->update(['updated_at' => now()->subDay()]);
            },
            'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])->and($result['rows'])->toHaveKeys(['applications', 'service_databases', 'application_previews', 'standalone_redis']),
        ]),
        'check: an unreachable server with the second copy of an application' => $check([], ['server' => 2, 'before' => fn () => DB::table('server_settings')->where('server_id', 2)->update(['is_reachable' => false])]),
        'check: a server that is not usable' => $check($all(), ['before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['is_usable' => false])]),
        'check: a build server' => $check($all(), ['before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['server_role' => 'build'])]),
        'check: the proxy stopped' => $check($all(['proxy' => $sentinel('coolify-proxy', $labels([]), 'exited', null)]), ['before' => fn () => $proxyOf(['unknown_host_status' => 404])]),
        'check: refreshes the fallback of the proxy' => $check($all(), ['before' => fn () => $proxyOf(['unknown_host_status' => 404, 'status' => 'exited'])]),
        'check: the proxy changes now' => $check($all(['proxy' => null]), ['before' => fn () => Cache::put('proxy-transition:server-1', true, 60)]),
        'check: the proxy is stopped by the user' => $check($all(['proxy' => null]), ['before' => fn () => $proxyOf(['force_stop' => true])]),
        'check: starts a missing proxy' => $check($all(['proxy' => null, 'app-1' => null]), ['ssh' => [$free], 'cache' => ['proxy-transition:server-1'], 'before' => $saved,
            'check' => fn (array $result) => expect(implode("\n", $refs($result)))->toContain('ContainerRestarted', 'ProxyStatusChanged')]),
        'check: a missing proxy cannot start' => $check($all(['proxy' => null]), ['ssh' => [$free, ['match' => 'up -d --wait', 'exit_code' => 1, 'stderr' => 'no such image']], 'before' => $saved]),
        'check: starts the missing proxy of a swarm' => $check([], ['before' => $swarm, 'ssh' => [
            ['match' => "name=coolify-proxy_traefik'", 'stdout' => ''],
            ['match' => 'docker service inspect', 'stdout' => $lines([$service('app-2_web', $application(2, 'web'))])],
            ['match' => 'docker service ls --format', 'stdout' => $lines([['Name' => 'app-2_web', 'Replicas' => '1/1']])],
        ]]),
        ...collect([
            'missing' => [], 'stopped' => [$sentinel('coolify-log-drain', $labels(['coolify.logDrainConfigVersion' => '5']), 'exited')],
            'old' => [$sentinel('coolify-log-drain', $labels(['coolify.logDrainConfigVersion' => '4']))], 'current' => [$sentinel('coolify-log-drain', $labels(['coolify.logDrainConfigVersion' => '5']))],
        ])->mapWithKeys(fn (array $drain, string $name): array => ["check: a log drain that is $name" => $check($all($drain), [
            'before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['logdrain_type' => 'newrelic', 'is_sentinel_enabled' => false]),
        ])])->all(),

        'containers: saves each new status' => $docker($all([
            'app-1' => $sentinel('app-1-x', $application(1, 'app-1-x'), 'running', 'unhealthy'),
            'db' => $sentinel('db-app-2', $application(2, 'db'), 'restarting', null),
            'preview' => $sentinel('app-1-pr-7', $application(1, 'app-1-pr-7', ['coolify.pullRequestId' => '7']), 'running', 'starting'),
            'api' => $sentinel('api-service-1', $part('application', 'part-api', 'api'), 'restarting', null),
            'job' => $sentinel('job-service-1', $part('application', 'part-job', 'job')),
            'service-db' => $sentinel('service-db-service-1', $part('database', 'part-db', 'service-db'), 'dead', null),
            'redis' => $sentinel('redis-1', $database('redis-1'), 'exited', null),
        ])),
        'containers: skips a server that is not usable' => $docker($all(), ['before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['is_usable' => false])]),
        'containers: resources without a container' => $docker([$proxy, $tcp('postgres-1')], [
            'check' => fn (array $result) => expect(implode("\n", $refs($result)))->toContain('NotifyResourceStoppedJob Application:1', 'NotifyResourceStoppedJob StandalonePostgresql:1'),
        ]),
        'containers: an application that Docker replaces in a crash loop' => $docker($all(['app-1' => null, 'web' => null, 'db' => null, 'migrate' => null]), ['before' => function () {
            DB::table('applications')->where('id', 1)->update(['restart_count' => 2, 'last_restart_at' => now()->subSeconds(29)]);
            DB::table('applications')->where('id', 2)->update(['restart_count' => 2, 'last_restart_at' => now()->subSeconds(30)]);
        }]),
        'containers: parts that the restart limit stopped' => $docker($all(['app-1' => null, 'api' => null, 'service-db' => null]), ['before' => function () {
            DB::table('applications')->where('id', 1)->update(['restart_limit_reached' => true, 'restart_count' => 7, 'status' => 'exited:unhealthy']);
            DB::table('service_applications')->where('id', 1)->update(['restart_limit_reached' => true, 'restart_count' => 7]);
        }]),
        'containers: databases with the same id' => $docker($all(['postgres' => null])),
        'containers: counts restarts and stops at the limit' => $docker($all([
            'app-1' => $sentinel('app-1-x', $application(1, 'app-1-x'), 'running', 'healthy', 3),
            'web' => $sentinel('web-app-2', $application(2, 'web'), 'restarting', null, 5),
            'preview' => $sentinel('app-1-pr-7', $application(1, 'app-1-pr-7', ['coolify.pullRequestId' => '7']), 'running', 'healthy', 5),
            'api' => $sentinel('api-service-1', $part('application', 'part-api', 'api'), 'running', 'healthy', 6),
            'redis' => $sentinel('redis-1', $database('redis-1'), 'running', 'healthy', 2),
        ])),
        'containers: starts a missing database proxy' => $docker($all(['postgres-proxy' => null]), [
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('postgres-1-proxy', 'up -d'),
        ]),
        'containers: a database proxy that fails' => $docker($all(['postgres-proxy' => null]), ['ssh' => [['match' => 'up -d', 'exit_code' => 1, 'stderr' => 'no such image']], 'outcome' => 'failed']),
        'check: a database proxy that fails does not stop the check' => $check($all(['postgres-proxy' => null]), ['ssh' => [['match' => 'up -d', 'exit_code' => 1, 'stderr' => 'no such image']]]),
        'containers: replaces an old database proxy' => $docker($all(['postgres-proxy' => $tcp('postgres-1', '2')])),
        'containers: stops the proxies of private databases' => $docker($all(['redis-proxy' => $tcp('redis-1', '3', 'exited'), 'part-proxy' => $tcp('part-db')]), [
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('redis-1-proxy', 'part-db-proxy'),
        ]),
        'containers: starts the proxy of a public service database' => $docker($all(), ['before' => fn () => DB::table('service_databases')->where('id', 1)->update(['is_public' => true, 'public_port' => 5500, 'image' => 'postgres:16'])]),
        'containers: the Coolify host with the database of Coolify' => $docker([...$all(['proxy' => $proxy]), $sentinel('coolify-db', ['com.docker.compose.service' => 'postgres'])], ['server' => 0, 'before' => $instance = function () {
            StandalonePostgresql::forceCreate(['id' => 0, 'uuid' => 'coolify-db', 'name' => 'coolify-db', 'postgres_password' => 'p', 'status' => 'running:healthy', 'environment_id' => null, 'destination_id' => 0, 'destination_type' => StandaloneDocker::class]);
        }]),
        'containers: the database of Coolify is not in the list' => $docker([$proxy], ['server' => 0, 'before' => $instance]),
        'check: an unreachable Coolify host' => $check([], ['server' => 0, 'before' => function () use ($instance) {
            $instance();
            DB::table('server_settings')->where('server_id', 0)->update(['is_reachable' => false]);
        }]),
        'check: a Swarm manager' => $check([], [
            'before' => $swarm,
            'ssh' => [
                ['match' => 'docker service inspect', 'stdout' => $lines([
                    $service('coolify-proxy_traefik', []), $service('app-1_x', ['coolify.managed' => 'true', 'coolify.applicationId' => '1', 'coolify.applicationUuid' => 'app-1', 'coolify.pullRequestId' => '0', 'coolify.name' => 'app-1']),
                    $service('app-2_web', $application(2, 'web')), $service('coolify-proxy_postgres-1', []), $service('postgres-1_x', $database('postgres-1')),
                ])],
                ['match' => 'docker service ls --format', 'stdout' => $lines([['Name' => 'coolify-proxy_traefik', 'Replicas' => '1/1'], ['Name' => 'app-1_x', 'Replicas' => '2/2'], ['Name' => 'app-2_web', 'Replicas' => '0/1'], ['Name' => 'postgres-1_x', 'Replicas' => '1/1']])],
            ],
        ]),
    ],
];
