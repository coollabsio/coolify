<?php

use App\Actions\Service\DeployServiceApplication;
use App\Actions\Service\RestartService;
use App\Actions\Service\StartService;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Services\ImageScan\ImageStartPin;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoStubs\Vault;

/*
 * The start of a service and of one of its parts. Service 1 runs on a root server. Service 2 runs on a server with a
 * sudo user, and joins the network of its destination.
 */
$ref = fn (string $model, int $id): array => ['model' => $model, 'id' => $id];
$start = fn (int $id, array $more = []): array => ['service' => $ref('Service', $id), ...$more];
$deploy = fn (string $model, int $id, array $more = []): array => ['serviceApplication' => $ref($model, $id), ...$more];
$refused = ['stderr' => 'Error response from daemon: permission denied', 'exit_code' => 1];
$expected = ['resource-stop-expected:App\Models\ServiceApplication:1', 'resource-stop-expected:App\Models\ServiceDatabase:1'];
$command = fn (array $result): string => $result['rows']['activity_log']['added'][1]['properties']['command']['encrypted'];
$missing = fn (int $count): array => ['match' => 'printf "%s:%s\n" "$i" "$state"', 'stdout' => implode("\n", array_map(fn (int $i): string => "$i:missing", range(1, $count)))];
$confined = ['match' => 'readlink -f', 'stdout' => 'OK'];
// Service 1 has the container of a removed volume, one with a volume that it still has, and one of another project.
$mounts = fn (string $service, string $volume, string $path = '/var/lib/postgresql/data'): string => json_encode([
    'name' => "/$service-service-1", 'service' => $service, 'imageVolumes' => [$path => (object) []],
    'mounts' => [['Type' => 'volume', 'Name' => $volume, 'Destination' => $path], ['Type' => 'bind', 'Source' => '/srv', 'Destination' => '/srv']],
]);
$removed = ['match' => 'com.docker.compose.project=', 'stdout' => $mounts('worker', 'service-1_old', '/cache')."\n".$mounts('db', 'service-1_db-data')."\n".$mounts('gone', 'service-1_old')];
// The output of the start has the secrets.
$printed = ['match' => 'docker compose --project-directory', 'stdout' => implode("\n", ['remote-secret-one', 'ops-secret-two', 'pa$$w${X}rd #1', 'pa$$$$w$${X}rd #1', 'second-line', '{{vault.TOKEN}}'])."\n"];
$remote = fn (int $id, ?array $variables = null): Closure => function () use ($id, $variables): void {
    $service = Service::findOrFail($id);
    Vault::link($service);
    SharedEnvironmentVariable::create(['key' => 'REMOTE', 'value' => 'x-{{vault.TOKEN}}', 'type' => 'team', 'team_id' => 0]);
    Vault::variables($service, $variables ?? ['SERVICE_TOKEN' => '{{vault.TOKEN}}', 'A' => 'a {{vault.TOKEN}} {{ vault.ops.TOKEN }} $HOME', 'DOLLAR' => ['value' => '{{vault.DOLLAR}}', 'is_literal' => true], 'QUOTES' => '{{vault.QUOTES}}',
        'SLASH' => '{{vault.SLASH}}', 'LINES' => ['value' => '{{vault.LINES}}', 'is_multiline' => true], 'REMOTE_JSON' => '{{vault.JSON}}', 'REMOTE_EMPTY' => '{{vault.EMPTY}}', 'REMOTE_SHARED' => '{{team.REMOTE}}']);
};
// PHP sorts the variables of the hash by their encrypted values, which are new in each run.
$anyHash = function (array $result): array {
    foreach ($result['rows']['services']['changed'] ?? [] as $id => $columns) {
        if (isset($columns['config_hash'])) {
            $result['rows']['services']['changed'][$id]['config_hash'][1] = '<hash>';
        }
    }

    return $result;
};
$hidden = fn (array $result) => expect($result['rows']['activity_log']['added'][1]['description'])->not->toContain('remote-secret-one')->not->toContain('ops-secret-two')->not->toContain('second-line')
    ->and(json_encode($result['outside']['http']))->toContain('vault.example.com');
$maintained = fn (int $id, string $proxy): Closure => function () use ($id, $proxy): void {
    $server = Service::findOrFail($id)->server;
    $server->proxy->set('type', $proxy);
    $server->saveQuietly();
    DB::table('services')->where('id', $id)->update(['is_maintenance_enabled' => true]);
    DB::table('service_applications')->where('service_id', $id)->update(['fqdn' => 'https://shop.example.com/a']);
    // The variables of the new domain, so that the start does not write them.
    Service::findOrFail($id)->parse();
    // PHP reads the variables without an order, and an index gives changed rows in another order than the table.
    DB::statement('CLUSTER environment_variables USING environment_variables_pkey');
};
// Go changes nothing and queues the same job for Horizon.
$handedOver = fn (string $job, array $columns, ?Closure $before = null): array => [
    'job' => $job,
    'args' => $start(1),
    'runtimes' => ['go'],
    'before' => function () use ($columns, $before) {
        DB::table('services')->where('id', 1)->update(['updated_at' => now(), ...$columns]);
        $before && $before();
    },
    'outcome' => 'done',
    'check' => fn (array $result) => expect($result['rows'])->toBe([])
        ->and($result['outside']['ssh'])->toBe([])
        ->and(array_column($result['queued'], 'class'))->toBe([$job]),
];

return [
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        $team = Team::factory()->create(['id' => 0]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        $project = Project::factory()->create(['team_id' => 0, 'name' => 'Shop']);
        $environment = Environment::where('project_id', $project->id)->firstOrFail();
        foreach ([0 => 'root', 1 => 'deploy'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => $team->id, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'is_image_scan_enabled' => false, 'wildcard_domain' => 'http://apps.example.com']);
        DB::table('server_settings')->where('server_id', 1)->update(['docker_version' => '28.0.1']);
        SharedEnvironmentVariable::create(['key' => 'REGION', 'value' => 'eu-central', 'type' => 'team', 'team_id' => 0]);

        $files = [
            1 => <<<'YAML'
                services:
                  web:
                    image: 'nginx:1.27'
                    environment:
                      - SERVICE_FQDN_WEB_80
                      - 'DB_PASSWORD=${SERVICE_PASSWORD_DB}'
                      - 'MODE=${MODE:-production}'
                      - 'EMPTY=${EMPTY}'
                      - PASSED
                    volumes:
                      - 'web-data:/data'
                      - type: bind
                        source: ./nginx.conf
                        target: /etc/nginx/nginx.conf
                        content: "events {}\n"
                  my.worker-1:
                    image: 'busybox:1'
                  worker:
                    image: 'busybox:1'
                  db:
                    image: 'postgres:16'
                    environment:
                      - 'POSTGRES_PASSWORD=${SERVICE_PASSWORD_DB}'
                    volumes:
                      - 'db-data:/var/lib/postgresql/data'
                YAML,
            2 => <<<'YAML'
                services:
                  app:
                    image: 'ghcr.io/example/app:2'
                    volumes:
                      - '${DATA_DIR:-./data}:/data'
                      - './logs:/logs'
                  agent:
                    image: 'busybox:1'
                    network_mode: host
                  cache:
                    image: 'redis:7'
                YAML,
        ];
        foreach ($files as $id => $file) {
            $service = Service::factory()->create([
                'id' => $id, 'uuid' => "service-$id", 'name' => "Shop $id", 'server_id' => $id - 1, 'environment_id' => $environment->id, 'docker_compose_raw' => $file,
                'destination_type' => StandaloneDocker::class, 'destination_id' => StandaloneDocker::where('server_id', $id - 1)->value('id'),
            ]);
            $service->parse(isNew: true);
        }
        DB::table('services')->where('id', 2)->update(['connect_to_docker_network' => true]);
        DB::table('service_applications')->update(['status' => 'running', 'restart_count' => 3, 'restart_limit_reached' => true, 'last_restart_at' => now(), 'last_restart_type' => 'crash']);

        $variable = fn (string $key, ?string $value, array $more = []) => EnvironmentVariable::create(['key' => $key, 'value' => $value, 'resourceable_type' => Service::class, 'resourceable_id' => 1, ...$more]);
        $variable('PLAIN', 'a "quoted" \\ $MODE value');
        $variable('LITERAL', 'pa$$word\'s', ['is_literal' => true]);
        $variable('KEY_FILE', "line 1\nline 2\n", ['is_multiline' => true]);
        $variable('SHARED', '{{team.REGION}}');
        $variable('JSON', '{"cost":"$5","url":"https://example.com/ü"}');
        $variable('LINK', '$SERVICE_PASSWORD_DB');
        $variable('ONLY_DB', 'scoped', ['compose_services' => ['db']]);
        DB::table('environment_variables')->where('id', $variable('OLD', "it's \$MODE\tnow")->id)->update(['uses_legacy_escaping' => true]);
        DB::table('environment_variables')->where('id', $variable('OLD_LITERAL', 'a b', ['is_literal' => true])->id)->update(['uses_legacy_escaping' => true]);
    },

    'cases' => [
        'starts a service with applications, databases and files' => [
            'job' => StartService::class,
            'args' => $start(1),
            'ssh' => [$confined, $missing(1)],
            'cache' => $expected,
            'outcome' => 'done',
            'check' => function (array $result) use ($command) {
                $ssh = json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES);
                expect($ssh)->toContain('/data/coolify/services/service-1/docker-compose.yml', '.coolify.db.env', 'ONLY_DB', 'nginx.conf')
                    ->and($command($result))->toContain('up -d --remove-orphans --force-recreate --build < /dev/null', 'docker network create --attachable service-1')
                    ->and($result['rows']['services']['changed'][1])->toHaveKey('config_hash')
                    ->and($result['rows']['service_applications']['changed'][1]['restart_count'])->toBe([3, 0])
                    ->and(array_column($result['queued'], 'class'))->toContain('App\Jobs\CoolifyTask', 'App\Jobs\ServerFilesFromServerJob');
            },
        ],
        'starts a service with sudo and connects its containers to the destination network' => [
            'job' => StartService::class,
            'args' => $start(2, ['pullLatestImages' => true]),
            'before' => function () {
                DB::table('server_settings')->where('server_id', 1)->update(['logdrain_type' => 'axiom', 'is_image_scan_enabled' => true]);
                ImageStartPin::put(Service::find(2), 'redis:7', 'sha256:'.str_repeat('a', 64));
            },
            'ssh' => [$confined, $missing(1), ['match' => 'config --format json', 'stdout' => json_encode(['services' => ['app' => ['volumes' => [
                ['type' => 'bind', 'source' => '/srv/data', 'target' => '/data'], ['type' => 'bind', 'source' => '/data/coolify/services/service-2/logs', 'target' => '/logs'],
            ]]]])]],
            'cache' => ['image-scan:start-pin:App\Models\Service:2'],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($command($result))->toContain('pull < /dev/null', 'Pulling the scanned build of redis:7', '--no-start', 'docker network connect --alias', 'coolify-log-drain')->not->toContain('agent-service-2')
                ->and(array_column($result['queued'], 'class'))->toContain('App\Jobs\ScanResourceImagesJob'),
        ],
        'keeps the host path that Docker Compose resolves for a variable' => [
            'job' => StartService::class,
            'args' => $start(2),
            'before' => fn () => DB::table('local_file_volumes')->where('mount_path', '/data')->update(['fs_path' => '${DATA_DIR}/app', 'fs_path_hash' => hash('sha256', '${DATA_DIR}/app')]),
            'ssh' => [$confined, $missing(1), ['match' => 'config --format json', 'stdout' => json_encode(['services' => ['app' => ['volumes' => [['type' => 'bind', 'source' => '/srv/data/app', 'target' => '/data']]]]])]],
            'outcome' => 'done',
        ],
        'starts a service whose files are on the server already' => [
            'job' => StartService::class,
            'args' => $start(1),
            'before' => fn () => LocalFileVolume::query()->update(['pending_initialization' => false]),
            'ssh' => [$confined, ['match' => 'printf "%s:%s\n" "$i" "$state"', 'stdout' => '1:file']],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($command($result))->not->toContain('missing configuration file'),
        ],
        'reports a configuration file that it cannot write' => [
            'job' => StartService::class,
            'args' => $start(1),
            'ssh' => [['match' => 'readlink -f', 'stdout' => 'NOK'], $missing(1)],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($command($result))->toContain('Warning: Coolify cannot write the configuration file'),
        ],
        'adopts a file at the path of a new directory' => [
            'job' => StartService::class,
            'args' => $start(2),
            'before' => fn () => DB::table('local_file_volumes')->update(['is_directory' => true, 'pending_initialization' => true]),
            'ssh' => [$confined, ['match' => 'printf "%s:%s\n" "$i" "$state"', 'stdout' => '1:file'], ['match' => 'stat -c%s', 'stdout' => '12'], ['match' => 'head -c', 'stdout' => 'server text']],
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['rows']['local_file_volumes']))->toContain('server text'),
        ],
        'removes the containers of a deleted volume before the start' => [
            'job' => StartService::class,
            'args' => $start(1),
            'ssh' => [$confined, $missing(1), $removed],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($command($result))->toContain('worker-service-1')->not->toContain("docker stop 'db-service-1'"),
        ],
        'does not start a service when its files cannot be written' => [
            'job' => StartService::class,
            'args' => $start(1),
            'ssh' => [['match' => 'docker-compose.yml', ...$refused]],
            'outcome' => 'failed',
            'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('activity_log'),
        ],
        'replaces the hash of an older configuration' => [
            'job' => StartService::class,
            'args' => $start(1),
            'before' => fn () => DB::table('services')->where('id', 1)->update(['config_hash' => 'outdated', 'docker_compose' => null]),
            'ssh' => [$confined, $missing(1)],
            'outcome' => 'done',
        ],
        'fails to start a service without a server' => [
            'job' => StartService::class,
            'args' => $start(1),
            'before' => fn () => DB::table('services')->where('id', 1)->update(['server_id' => 999]),
            'outcome' => 'failed',
            // PHP stops in the middle of the parser, without a rollback of its first writes.
            'normalize' => fn (array $result): array => [...$result, 'rows' => array_diff_key($result['rows'], ['service_applications' => 1, 'service_databases' => 1])],
        ],
        'fails to start a service with an invalid Compose file' => [
            'job' => StartService::class,
            'args' => $start(1),
            'before' => fn () => DB::table('services')->where('id', 1)->update(['docker_compose_raw' => "services:\n  web: [\n"]),
            'outcome' => 'failed',
        ],
        'starts a service with an empty Compose file' => [
            'job' => StartService::class,
            'args' => $start(1),
            'before' => fn () => DB::table('services')->where('id', 1)->update(['docker_compose_raw' => '', 'docker_compose' => null]),
            'outcome' => 'done',
        ],
        'starts a service in maintenance mode' => ['job' => StartService::class, 'args' => $start(1), 'normalize' => $anyHash, 'before' => $maintained(1, 'TRAEFIK'), 'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES))->toContain('coolify-maintenance.yaml')],
        'restarts a service in maintenance mode behind Caddy with sudo' => ['job' => RestartService::class, 'args' => $start(2, ['pullLatestImages' => false]), 'normalize' => $anyHash, 'before' => $maintained(2, 'CADDY'), 'outcome' => 'done'],
        'starts a service whose maintenance page cannot be written' => ['job' => StartService::class, 'args' => $start(1), 'normalize' => $anyHash, 'before' => $maintained(1, 'TRAEFIK'), 'ssh' => [['match' => 'error-pages', ...$refused]], 'outcome' => 'done'],
        'starts one application of a service in maintenance mode' => ['job' => DeployServiceApplication::class, 'args' => $deploy('ServiceApplication', 1), 'normalize' => $anyHash, 'before' => $maintained(1, 'TRAEFIK'), 'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->not->toContain('coolify-maintenance')],
        'gives a service of an old parser to PHP' => $handedOver(StartService::class, ['compose_parsing_version' => '2']),
        ...array_map(fn (array $case): array => ['normalize' => $anyHash, 'http' => Vault::replies(), 'ssh' => [$printed, $confined, $missing(1), $removed], 'outcome' => 'done', ...$case], [
            'starts a service with remote secrets' => ['job' => StartService::class, 'args' => $start(1), 'before' => $remote(1), 'check' => $hidden],
            'restarts a service with remote secrets and sudo' => ['job' => RestartService::class, 'args' => $start(2, ['pullLatestImages' => false]), 'before' => $remote(2), 'check' => $hidden],
            'starts one application with remote secrets' => ['job' => DeployServiceApplication::class, 'args' => $deploy('ServiceApplication', 1), 'before' => $remote(1), 'check' => $hidden],
            'keeps the service running when a secret is missing' => ['job' => StartService::class, 'args' => $start(1), 'before' => $remote(1, ['A' => '{{vault.NOPE}}']), 'outcome' => 'failed', 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])],
            'keeps the service running when the secret manager refuses' => ['job' => StartService::class, 'args' => $start(1), 'before' => $remote(1), 'http' => Vault::refusal(), 'outcome' => 'failed', 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])],
            'does not start an application when the secret manager refuses' => ['job' => DeployServiceApplication::class, 'args' => $deploy('ServiceApplication', 1), 'before' => $remote(1), 'http' => Vault::refusal(), 'outcome' => 'failed'],
            'keeps the reference of a literal variable without a secret manager' => ['job' => StartService::class, 'args' => $start(1), 'before' => fn () => Vault::variables(Service::findOrFail(1), ['A' => ['value' => '{{vault.TOKEN}}', 'is_literal' => true]])],
            'hides what it can when a secret is gone before the redaction' => ['job' => StartService::class, 'args' => $start(1), 'before' => $remote(1, ['A' => 'x{{vault.TOKEN}}', 'B' => 'y{{vault.LINES}}{{vault.TOKEN}}']),
                'http' => [['match' => 'api.doppler.com', 'sequence' => [['body' => Vault::SECRETS], ['body' => ['TOKEN' => 'remote-secret-one']]]]]],
        ]),

        'restarts a service after it has all images' => [
            'job' => RestartService::class,
            'args' => $start(1, ['pullLatestImages' => false]),
            'ssh' => [$confined, $missing(1)],
            'cache' => $expected,
            'outcome' => 'done',
            'check' => fn (array $result) => expect($command($result))->toContain('up --no-start --no-recreate', 'docker stop --time=30')
                ->and(json_encode($result['outside']['ssh']))->not->toContain('com.docker.compose.project='),
        ],
        'restarts a service with sudo' => [
            'job' => RestartService::class,
            'args' => $start(2, ['pullLatestImages' => false]),
            'ssh' => [$confined, $missing(1)],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($command($result))->toContain('docker stop --timeout=30'),
        ],
        'restarts a service with the latest images' => [
            'job' => RestartService::class,
            'args' => $start(1, ['pullLatestImages' => true]),
            'ssh' => [$confined, $missing(1)],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($command($result))->toContain('pull < /dev/null')->not->toContain('--no-recreate'),
        ],
        'does not restart a service when its server refuses the connection' => [
            'job' => RestartService::class,
            'args' => $start(2, ['pullLatestImages' => false]),
            'ssh' => [['match' => 'mkdir -p', 'stderr' => 'Permission denied (publickey).', 'exit_code' => 255]],
            'outcome' => 'failed',
        ],

        'starts one application of a service' => [
            'job' => DeployServiceApplication::class,
            'args' => $deploy('ServiceApplication', 1),
            'ssh' => [$confined, $missing(1), $removed],
            'cache' => $expected,
            'outcome' => 'done',
            'check' => fn (array $result) => expect($command($result))->toContain("up -d --no-deps 'web' < /dev/null")
                ->and($result['rows']['service_applications']['changed'][1])->not->toHaveKey('restart_count'),
        ],
        'starts one database with the latest image' => [
            'job' => DeployServiceApplication::class,
            'args' => $deploy('ServiceDatabase', 1, ['pullLatestImages' => true]),
            'ssh' => [$confined, $missing(1), $removed],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($command($result))->toContain("pull 'db' < /dev/null"),
        ],
        'builds one application with sudo and connects it to the destination network' => [
            'job' => DeployServiceApplication::class,
            'args' => $deploy('ServiceApplication', 4, ['forceRebuild' => true]),
            'ssh' => [$confined, $missing(1)],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($command($result))->toContain('--build --no-start', 'docker network connect --alias', 'docker start'),
        ],
        'does not connect an application with the network of the host' => [
            'job' => DeployServiceApplication::class,
            'args' => $deploy('ServiceApplication', 5),
            'ssh' => [$confined, $missing(1)],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($command($result))->not->toContain('--alias'),
        ],
        'does not start an application when its files cannot be written' => [
            'job' => DeployServiceApplication::class,
            'args' => $deploy('ServiceApplication', 1),
            'ssh' => [['match' => 'mv ', ...$refused]],
            'outcome' => 'failed',
        ],
        'fails for an application of a deleted service' => [
            'job' => DeployServiceApplication::class,
            'args' => $deploy('ServiceApplication', 1),
            'before' => fn () => DB::table('services')->where('id', 1)->update(['deleted_at' => now()]),
            'outcome' => 'failed',
        ],
    ],
];
