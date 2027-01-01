<?php

use App\Actions\Application\StopApplication;
use App\Actions\Application\StopApplicationOneServer;
use App\Actions\Application\StopApplicationPreview;
use App\Actions\Service\RestartServiceApplication;
use App\Actions\Service\StopService;
use App\Actions\Service\StopServiceApplication;
use App\Events\ApplicationStopFailed;
use App\Jobs\CancelSupersededDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Models\Team;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Event;

$ref = fn (string $model, int $id): array => ['model' => $model, 'id' => $id];
$service = fn (int $id, array $more = []): array => ['service' => $ref('Service', $id), ...$more];
$application = fn (int $id, array $more = []): array => ['serviceApplication' => $ref('ServiceApplication', $id), ...$more];
$database = fn (int $id, array $more = []): array => ['serviceApplication' => $ref('ServiceDatabase', $id), ...$more];
$expected = fn (string $model, int ...$ids): array => array_map(fn (int $id): string => "resource-stop-expected:App\\Models\\$model:$id", $ids);
$progress = fn (int $id): string => "stop-progress:App\\Models\\Service:$id";
$stopApplication = fn (int $id, array $more = []): array => ['application' => $ref('Application', $id), ...$more];
$container = fn (string $id, string $name, string $labels = ''): string => json_encode(['ID' => $id, 'Names' => $name, 'Labels' => $labels])."\n";
// The same container comes twice, because the commands of getCurrentApplicationContainerStatus() overlap.
$containers = ['match' => 'docker ps', 'stdout' => $container('a1', 'shop-1', 'coolify.pullRequestId=0').$container('a1', 'shop-1', 'coolify.pullRequestId=0').$container('b2', "shop-2'; reboot").$container('c3', 'shop-pr-7', 'x=y,coolify.pullRequestId=7')];
$refused = ['stderr' => 'Error response from daemon: permission denied', 'exit_code' => 1];

// Deployment 1 of an application was replaced, and deployment 2 waits.
$superseded = fn (int $server, ?int $buildServer = null, string $buildPack = 'nixpacks') => function () use ($server, $buildServer, $buildPack) {
    DB::table('applications')->where('id', 1)->update(['build_pack' => $buildPack]);
    foreach ([1 => 'cancelled-by-user', 2 => 'queued'] as $id => $status) {
        ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate([
            'id' => $id, 'application_id' => '1', 'deployment_uuid' => "deployment-$id", 'status' => $status, 'server_id' => $server, 'server_name' => "server-$server", 'application_name' => 'Shop',
            'build_server_id' => $id === 1 ? $buildServer : null, 'destination_id' => (string) StandaloneDocker::where('server_id', $server)->value('id'), 'commit' => 'HEAD', 'logs' => '[]', 'current_process_id' => $id === 1 ? '4711' : null,
        ]));
    }
};
$oneServer = fn (int $application, int $server, array $more = []): array => $more + ['job' => StopApplicationOneServer::class, 'args' => ['application' => $ref('Application', $application), 'server' => $ref('Server', $server)], 'ssh' => [$containers], 'outcome' => 'done'];
$preview = fn (int $application, array $args = [], array $more = []): array => $more + [
    'job' => StopApplicationPreview::class, 'args' => ['preview' => $ref('ApplicationPreview', 8), ...$args], 'ssh' => [$containers], 'cache' => $expected('ApplicationPreview', 8), 'outcome' => 'done',
    'before' => fn () => ApplicationPreview::withoutEvents(fn () => ApplicationPreview::forceCreate(['id' => 8, 'uuid' => 'preview-8', 'application_id' => $application, 'pull_request_id' => 7, 'pull_request_html_url' => 'https://example.com/7', 'status' => 'running', 'restart_count' => 4, 'restart_limit_reached' => true, 'last_restart_at' => now(), 'last_restart_type' => 'crash'])),
    'check' => fn (array $result) => expect($result['rows']['application_previews']['changed'][8]['status'][1])->toBe('exited'),
];
$cancel = ['deployment' => $ref('ApplicationDeploymentQueue', 1), 'teamId' => 0];
$helper = ['match' => 'docker ps -a', 'stdout' => "deployment-1\n"];

return [
    // These jobs must change nothing.
    'idle' => [
        'does not stop an application on one server of a swarm',
        'does not stop an application on a server that is not usable',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        $team = Team::factory()->create(['id' => 0]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        $project = Project::factory()->create(['team_id' => 0]);
        $environment = Environment::factory()->create(['project_id' => $project->id]);
        // Server 1 has a sudo user and Docker 28. Server 2 is not usable.
        foreach ([0 => 'root', 1 => 'deploy', 2 => 'root'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => $team->id, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        DB::table('server_settings')->where('server_id', 1)->update(['docker_version' => '28.0.1']);
        DB::table('server_settings')->where('server_id', 2)->update(['is_usable' => false]);

        foreach ([1 => 0, 2 => 1, 3 => 2, 4 => 0, 5 => 0] as $id => $server) {
            Service::factory()->create([
                'id' => $id, 'uuid' => "service-$id", 'name' => "Shop $id", 'server_id' => $server, 'environment_id' => $environment->id,
                'destination_type' => StandaloneDocker::class, 'destination_id' => StandaloneDocker::where('server_id', $server)->value('id'),
            ]);
        }
        // Service 4 has no containers, and service 5 has more than five.
        $parts = fn (int $service, array $applications, array $databases) => [
            ...array_map(fn (string $name) => ServiceApplication::forceCreate(['service_id' => $service, 'uuid' => "app-$service-$name", 'name' => $name, 'status' => 'running (healthy)',
                'restart_count' => 4, 'restart_limit_reached' => true, 'last_restart_at' => now(), 'last_restart_type' => 'crash']), $applications),
            ...array_map(fn (string $name) => ServiceDatabase::forceCreate(['service_id' => $service, 'uuid' => "db-$service-$name", 'name' => $name, 'status' => 'running']), $databases),
        ];
        $parts(1, ['web', 'worker'], ['postgres', 'redis']);
        $parts(2, ['web'], ['postgres']);
        $parts(3, ['web'], []);
        $parts(5, ['a', 'b', 'c', 'd', 'e'], ['postgres']);

        foreach (['queued', 'in_progress', 'finished'] as $status) {
            activity()->withProperties(['type_uuid' => 'service-1', 'status' => $status, 'server_uuid' => 'server-0'])->event('inline')->log('[]');
        }
        activity()->withProperties(['type_uuid' => 'service-2', 'status' => 'queued'])->event('inline')->log('[]');

        // Application 3 also runs on server 1, application 4 on a server that is not usable, and application 5 on a swarm.
        $swarm = Server::factory()->create(['id' => 3, 'uuid' => 'server-3', 'team_id' => $team->id, 'user' => 'root', 'ip' => '192.0.2.13', 'private_key_id' => $key->id]);
        DB::table('server_settings')->where('server_id', 3)->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'is_swarm_manager' => true]);
        $docker = fn (int $server): int => StandaloneDocker::where('server_id', $server)->value('id');
        foreach ([1 => ['nixpacks', 0], 2 => ['dockercompose', 1], 3 => ['nixpacks', 0], 4 => ['nixpacks', 2]] as $id => [$buildPack, $server]) {
            Application::factory()->create(['id' => $id, 'uuid' => "application-$id", 'build_pack' => $buildPack, 'environment_id' => $environment->id, 'destination_id' => $docker($server)]);
        }
        $pool = SwarmDocker::forceCreate(['uuid' => 'swarm-docker', 'name' => 'swarm', 'network' => 'swarm', 'server_id' => $swarm->id]);
        Application::factory()->create(['id' => 5, 'uuid' => 'application-5', 'environment_id' => $environment->id, 'destination_id' => $pool->id, 'destination_type' => SwarmDocker::class]);
        DB::table('additional_destinations')->insert(['application_id' => 3, 'server_id' => 1, 'standalone_docker_id' => $docker(1), 'status' => 'running:healthy']);
        DB::table('applications')->update(['status' => 'running:healthy', 'container_present' => true, 'restart_count' => 4, 'restart_limit_reached' => true, 'last_restart_at' => now(), 'last_restart_type' => 'crash']);
        DB::table('application_settings')->where('application_id', 2)->update(['stop_grace_period' => 90]);
    },

    'cases' => [
        'stops an application on one server' => $oneServer(3, 1, ['check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('192.0.2.11', 'shop-1')->not->toContain('192.0.2.10')]),
        'does not stop an application on one server of a swarm' => $oneServer(5, 3, ['check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])]),
        'fails to stop an application on a server that is not usable' => $oneServer(4, 2, ['outcome' => 'failed']),
        'fails to stop a container on one server' => $oneServer(2, 1, ['outcome' => 'failed', 'ssh' => [$containers, ['match' => 'docker stop'] + $refused]]),
        'stops a preview' => $preview(1),
        'stops a preview as another user with a new docker' => $preview(2),
        'stops a preview that reached its restart limit' => $preview(1, ['resetRestartCount' => false, 'removeContainer' => false]),
        'stops a preview when the container does not stop' => $preview(1, more: ['ssh' => [$containers, ['match' => 'docker stop'] + $refused]]),
        'stops a preview on a swarm' => $preview(5),
        'stops an application without its previews' => [
            'job' => StopApplication::class,
            'args' => $stopApplication(1),
            'ssh' => [$containers],
            'cache' => [...$expected('Application', 1), 'stop-progress:App\Models\Application:1'],
            'outcome' => 'done',
            'check' => function (array $result) {
                expect(json_encode($result['outside']['ssh']))->toContain('shop-1')->not->toContain('docker stop --time=30 shop-pr-7', 'network rm')
                    ->and($result['rows']['applications']['changed'][1])->toHaveKeys(['status', 'container_present', 'restart_count'])
                    ->and(json_encode($result['queued']))->toContain('CleanupDocker', 'ServiceStatusChanged');
            },
        ],
        'stops a Compose application with its previews and networks' => [
            'job' => StopApplication::class,
            'args' => $stopApplication(2, ['previewDeployments' => true, 'dockerCleanup' => false]),
            'ssh' => [$containers],
            'cache' => $expected('Application', 2),
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('--timeout=90', 'shop-pr-7', 'network rm'),
        ],
        'keeps the containers and the restart count' => [
            'job' => StopApplication::class,
            'args' => $stopApplication(2, ['removeContainers' => false, 'resetRestartCount' => false]),
            'ssh' => [$containers],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows']['applications']['changed'][2])->not->toHaveKeys(['container_present', 'restart_count']),
        ],
        'stops an application on its additional server' => [
            'job' => StopApplication::class,
            'args' => $stopApplication(3),
            'ssh' => [$containers],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('192.0.2.10', '192.0.2.11'),
        ],
        'reports the errors of all servers' => [
            'job' => StopApplication::class,
            'args' => $stopApplication(3),
            'before' => function () {
                DB::table('server_settings')->where('server_id', 0)->update(['is_usable' => false]);
                Event::listen(ApplicationStopFailed::class, fn (ApplicationStopFailed $event) => Cache::put('stop-failed', [$event->teamId, $event->applicationUuid, $event->message], 60));
            },
            'ssh' => [$containers, ['match' => 'docker stop', ...$refused]],
            'cache' => ['stop-failed'],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('applications')
                ->and($result['cache']['stop-failed'][0][2])->toContain('is not functional', 'permission denied'),
        ],
        'reports a list of containers that fails' => [
            'job' => StopApplication::class,
            'args' => $stopApplication(1),
            'ssh' => [['match' => 'docker ps', ...$refused]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('applications'),
        ],
        'does not stop an application on a server that is not usable' => ['job' => StopApplication::class, 'args' => $stopApplication(4), 'outcome' => 'done'],
        'removes the stack of a swarm application' => [
            'job' => StopApplication::class,
            'args' => $stopApplication(5, ['removeContainers' => false]),
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('docker stack rm'),
        ],
        'marks an application without containers as exited' => [
            'job' => StopApplication::class,
            'args' => $stopApplication(1),
            'before' => fn () => DB::table('applications')->where('id', 1)->update(['status' => 'exited:unhealthy']),
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows']['applications']['changed'][1])->not->toHaveKey('last_online_at'),
        ],

        'stops a service with several applications and databases' => [
            'job' => StopService::class,
            'args' => $service(1),
            'cache' => [...$expected('ServiceApplication', 1, 2), ...$expected('ServiceDatabase', 1, 2), $progress(1)],
            'outcome' => 'done',
            'check' => function (array $result) {
                expect($result['rows'])->toHaveKeys(['service_applications', 'service_databases', 'activity_log'])
                    ->and(array_column($result['queued'], 'class'))->toContain('App\Actions\Server\CleanupDocker')
                    ->and(json_encode($result['outside']['ssh']))->toContain('docker stop', 'docker rm -f');
            },
        ],
        'stops a service with sudo and removes its networks' => [
            'job' => StopService::class,
            'args' => $service(2, ['deleteConnectedNetworks' => true, 'dockerCleanup' => false]),
            'cache' => [...$expected('ServiceApplication', 3), ...$expected('ServiceDatabase', 3)],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('--timeout=30', 'docker network rm'),
        ],
        'gives more than five containers less time' => [
            'job' => StopService::class,
            'args' => $service(5),
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('--time=10'),
        ],
        'stops a service without containers' => ['job' => StopService::class, 'args' => $service(4), 'outcome' => 'done'],
        'skips the cleanup shortly after another one' => [
            'job' => StopService::class,
            'args' => $service(1),
            'before' => fn () => Cache::put('docker-cleanup-last-run-server-0', true, 600),
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['queued']))->not->toContain('CleanupDocker'),
        ],
        'keeps the start of the countdown' => [
            'job' => StopService::class,
            'args' => $service(1),
            'before' => fn () => Cache::put($progress(1), ['started_at' => 5, 'timeout' => 30], 100),
            'ssh' => [['match' => 'docker stop', ...$refused]],
            'cache' => [$progress(1)],
            'outcome' => 'done',
        ],
        'keeps the status when Docker refuses the stop' => [
            'job' => StopService::class,
            'args' => $service(1),
            'ssh' => [['match' => 'docker stop', ...$refused]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('service_applications'),
        ],
        'keeps the exited status when Docker refuses the removal' => [
            'job' => StopService::class,
            'args' => $service(1),
            'ssh' => [['match' => 'docker rm -f', ...$refused]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows'])->toHaveKey('service_applications')
                ->and(json_encode($result['queued']))->not->toContain('CleanupDocker'),
        ],
        'does not stop on a server that is not usable' => [
            'job' => StopService::class,
            'args' => $service(3),
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([]),
        ],
        'cancels the start of a service whose server is gone' => [
            'job' => StopService::class,
            'args' => $service(1),
            'before' => fn () => DB::table('servers')->where('id', 0)->update(['deleted_at' => now()]),
            'outcome' => 'done',
        ],
        'stops a service in the trash' => [
            'job' => StopService::class,
            'args' => $service(1),
            'before' => fn () => DB::table('services')->where('id', 1)->update(['deleted_at' => now()]),
            'outcome' => 'done',
        ],

        'stops one application of a service' => [
            'job' => StopServiceApplication::class,
            'args' => $application(1),
            'cache' => $expected('ServiceApplication', 1),
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows']['service_applications']['changed'][1])->toHaveKeys(['status', 'restart_count', 'last_online_at']),
        ],
        'keeps the restart count of an application' => [
            'job' => StopServiceApplication::class,
            'args' => $application(3, ['resetRestartCount' => false]),
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows']['service_applications']['changed'][3])->not->toHaveKey('restart_count'),
        ],
        'removes the container of a service database' => [
            'job' => StopServiceApplication::class,
            'args' => $database(3, ['removeContainer' => true]),
            'ssh' => [['match' => 'docker rm -f', ...$refused]],
            'cache' => $expected('ServiceDatabase', 3),
            'outcome' => 'done',
        ],
        'restarts one application of a service' => [
            'job' => RestartServiceApplication::class,
            'args' => $application(1),
            'cache' => $expected('ServiceApplication', 1),
            'outcome' => 'done',
            'check' => fn (array $result) => expect(array_keys($result['rows']))->toBe(['server_settings']),
        ],
        'restarts one database of a service with sudo' => [
            'job' => RestartServiceApplication::class,
            'args' => $database(3),
            'cache' => $expected('ServiceDatabase', 3),
            'outcome' => 'done',
        ],
        'fails when Docker cannot stop the application' => [
            'job' => StopServiceApplication::class,
            'args' => $application(1),
            'ssh' => [['match' => 'docker stop', ...$refused]],
            'cache' => $expected('ServiceApplication', 1),
            'outcome' => 'failed',
        ],
        'fails when Docker cannot restart the database' => [
            'job' => RestartServiceApplication::class,
            'args' => $database(1),
            'ssh' => [['match' => 'docker restart', ...$refused]],
            'outcome' => 'failed',
        ],

        'removes the helper of a replaced deployment and starts the next one' => [
            'job' => CancelSupersededDeploymentJob::class,
            'args' => $cancel,
            'before' => $superseded(0),
            'ssh' => [$helper],
            'outcome' => 'done',
            'check' => function (array $result) {
                expect($result['rows']['application_deployment_queues']['changed'][1])->toHaveKeys(['logs', 'current_process_id'])
                    ->and($result['rows']['application_deployment_queues']['changed'][2])->toHaveKey('status')
                    ->and(json_encode($result['outside']['ssh']))->toContain('docker rm -f deployment-1')->not->toContain('coolify-railpack')
                    ->and(json_encode($result['queued']))->toContain('ApplicationDeploymentJob');
            },
        ],
        'removes the helper on the build server and stops the Railpack builder' => [
            'job' => CancelSupersededDeploymentJob::class,
            'args' => $cancel,
            'before' => $superseded(0, 1, 'railpack'),
            'ssh' => [$helper],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('192.0.2.10', '192.0.2.11', 'coolify-railpack.lock'),
        ],
        'notes that a replaced deployment has no helper' => [
            'job' => CancelSupersededDeploymentJob::class,
            'args' => $cancel,
            'before' => $superseded(1),
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->not->toContain('docker rm'),
        ],
        'starts the next deployment when the helper cannot be removed' => [
            'job' => CancelSupersededDeploymentJob::class,
            'args' => $cancel,
            'before' => $superseded(0),
            'ssh' => [$helper, ['match' => 'docker rm', ...$refused]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows']['application_deployment_queues']['changed'][1])->not->toHaveKey('logs')
                ->and($result['rows']['application_deployment_queues']['changed'][2])->toHaveKey('status'),
        ],
        'removes the helper when the build server refuses' => [
            'job' => CancelSupersededDeploymentJob::class,
            'args' => $cancel,
            'before' => $superseded(0, 1),
            'ssh' => [$helper, ['match' => 'docker rm', 'sequence' => [$refused, []]]],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['rows']['application_deployment_queues']['changed'][1]))->toContain('Deployment container stopped.')
                ->and($result['rows']['application_deployment_queues']['changed'][2])->toHaveKey('status'),
        ],
        'does not touch the server of another team' => [
            'job' => CancelSupersededDeploymentJob::class,
            'args' => [...$cancel, 'teamId' => 9],
            'before' => $superseded(0),
            'ssh' => [$helper],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->not->toContain('docker ps'),
        ],
    ],
];
