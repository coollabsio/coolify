<?php

use App\Jobs\FinalizeResourceMigrationJob;
use App\Jobs\HostPathCloneJob;
use App\Jobs\VolumeCloneJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\SwarmDocker;
use App\Models\Team;
use Illuminate\Support\Facades\DB;

$model = fn (string $class, int $id): array => ['model' => $class, 'id' => $id];

/** Copies old-<volume> to new-<volume>. The volumes are 1 of an application, 2 of a database, 3 and 4 of a service, 5 of nobody. */
$volume = fn (int $from, ?int $to, int $row = 1, array $case = []): array => [
    'job' => VolumeCloneJob::class,
    'args' => ($case['args'] ?? []) + [
        'sourceVolume' => "old-$row", 'targetVolume' => "new-$row", 'sourceServer' => $model('Server', $from),
        'targetServer' => $to === null ? null : $model('Server', $to), 'persistentVolume' => $model('LocalPersistentVolume', $row),
    ],
    'outcome' => 'done',
    ...array_diff_key($case, ['args' => 0]),
];
$path = fn (int $from, int $to, string $source, string $target, array $case = []): array => [
    'job' => HostPathCloneJob::class,
    'args' => ['sourcePath' => $source, 'targetPath' => $target, 'sourceServer' => $model('Server', $from), 'targetServer' => $model('Server', $to)],
    'outcome' => 'done',
    ...$case,
];
/** Moves a resource to the network 50 of server 2, or to the swarm 60 of server 3. */
$finalize = fn (string $class, array $case = [], int $network = 50): array => [
    'job' => FinalizeResourceMigrationJob::class,
    'args' => ['resource' => $model($class, 1), 'destination' => $model($network === 50 ? 'StandaloneDocker' : 'SwarmDocker', $network)],
    'outcome' => 'done',
    ...$case,
];
$moved = fn (string $table): Closure => fn (array $result) => expect($result['rows'][$table]['changed'][1]['destination_id'][1])->toBe(50);
$inspect = fn (string $driver, mixed $options): array => ['match' => 'docker volume inspect', 'stdout' => json_encode([['Name' => 'old', 'Driver' => $driver, 'Options' => $options]])];
$plain = $inspect('local', null);
$temporary = ['match' => 'mktemp', 'stdout' => "/var/tmp/coolify-clone.AbCdEf1234\n"];
$fails = fn (string $match): array => ['match' => $match, 'exit_code' => 1, 'stderr' => 'no space left on device'];
$scripts = fn (array $result): string => implode("\n", array_column($result['outside']['ssh'], 'stdin'));
$runs = fn (string ...$texts): Closure => fn (array $result) => expect($scripts($result))->toContain(...$texts);
$nothing = fn (array $result) => expect($scripts($result))->not->toContain('docker volume create', 'docker run');

return [
    // These jobs must change nothing.
    'idle' => [
        'volume: the same name on one server is no copy',
        'path: the same path on one server is no copy',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        Team::factory()->create(['id' => 0]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        // 0 and 1 have root, 2 and 3 have a non-root user.
        foreach ([0 => 'root', 1 => 'root', 2 => 'deploy', 3 => 'ops'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'name' => "server $id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f']);
        $project = Project::factory()->create(['team_id' => 0]);
        $environment = Environment::factory()->create(['project_id' => $project->id]);
        $docker = StandaloneDocker::query()->where('server_id', 1)->firstOrFail();
        $place = ['environment_id' => $environment->id, 'destination_id' => $docker->id, 'destination_type' => $docker->getMorphClass()];
        $service = Service::factory()->create(['server_id' => 1, 'uuid' => 'service-main', ...$place]);
        $owners = [
            Application::factory()->create(['uuid' => 'app-main', ...$place]),
            StandalonePostgresql::create(['name' => 'db', 'uuid' => 'db-main', 'postgres_password' => 'secret', ...$place]),
            ServiceApplication::create(['name' => 'web', 'service_id' => $service->id]),
            ServiceDatabase::create(['name' => 'db', 'service_id' => $service->id]),
        ];
        LocalPersistentVolume::query()->delete();
        foreach ($owners as $index => $owner) {
            LocalPersistentVolume::forceCreate(['id' => $index + 1, 'name' => 'new-'.($index + 1), 'mount_path' => '/data', 'resource_id' => $owner->id, 'resource_type' => $owner->getMorphClass()]);
        }
        LocalPersistentVolume::forceCreate(['id' => 5, 'name' => 'new-5', 'mount_path' => '/data', 'resource_id' => 999, 'resource_type' => Application::class]);
        StandaloneDocker::forceCreate(['id' => 50, 'uuid' => 'docker-far', 'name' => 'far', 'network' => 'far', 'server_id' => 2]);
        SwarmDocker::withoutEvents(fn () => SwarmDocker::forceCreate(['id' => 60, 'uuid' => 'swarm-far', 'name' => 'swarm', 'network' => 'swarm', 'server_id' => 3]));
        $owners[0]->forceFill(['fqdn' => 'https://app.example.com', 'status' => 'running:healthy', 'docker_compose' => 'services: {}', 'custom_labels' => base64_encode('old')])->save();
        $owners[0]->additional_networks()->attach($docker->id, ['server_id' => 1]);
        $service->forceFill(['docker_compose_raw' => "services:\n  web:\n    image: nginx\n    volumes:\n      - './web.conf:/etc/web.conf'\n"])->save();
        DB::table('service_applications')->update(['status' => 'running:healthy']);
        DB::table('service_databases')->update(['status' => 'running:healthy']);
        DB::table('standalone_postgresqls')->update(['status' => 'running:healthy', 'started_at' => '2026-02-01 00:00:00']);
        foreach ($owners as $owner) {
            foreach (['./web.conf' => false, '/srv/host.conf' => true] as $path => $host) {
                LocalFileVolume::create(['fs_path' => $path, 'mount_path' => '/etc/'.basename($path), 'content' => 'a = 1', 'is_directory' => false, 'is_host_file' => $host, 'resource_id' => $owner->id, 'resource_type' => $owner->getMorphClass()]);
            }
        }
        DB::table('local_file_volumes')->update(['pending_initialization' => false]);
        DB::statement("SELECT setval('local_persistent_volumes_id_seq', 100)");
    },

    'cases' => [
        'volume: copies on one server' => $volume(1, null, 1, ['ssh' => [$plain], 'check' => fn (array $result) => expect($scripts($result))->toContain('cp -a /source/. /target/', 'com.docker.compose.project=app-main')
            ->and($result['rows']['local_persistent_volumes']['changed'][1]['ignores_compose_driver_options'])->toBe([false, true])]),
        'volume: copies on one server with a non-root user' => $volume(2, 2, 2, ['ssh' => [$plain], 'check' => $runs('sudo', 'com.docker.compose.project=db-main')]),
        'volume: labels the volume of a service application' => $volume(1, 1, 3, ['ssh' => [$plain], 'check' => $runs('com.docker.compose.project=service-main')]),
        'volume: labels the volume of a service database' => $volume(1, 1, 4, ['ssh' => [$plain], 'check' => $runs('com.docker.compose.project=service-main')]),
        'volume: sets no labels without a resource' => $volume(1, 1, 5, ['ssh' => [$plain], 'check' => fn (array $result) => expect($scripts($result))->not->toContain('--label')]),
        'volume: sets no labels for a deleted resource' => $volume(1, 1, 1, ['ssh' => [$plain], 'before' => fn () => DB::table('applications')->update(['deleted_at' => now()])]),
        'volume: the same name on one server is no copy' => $volume(1, 1, 1, ['args' => ['targetVolume' => 'old-1'], 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])]),
        'volume: skips a missing volume' => $volume(1, 1, 1, ['ssh' => [['match' => 'docker volume inspect', 'stdout' => '[]']], 'check' => $nothing]),
        'volume: skips a volume with an unreadable description' => $volume(1, 0, 1, ['ssh' => [['match' => 'docker volume inspect', 'stdout' => 'oops']], 'check' => $nothing]),
        'volume: keeps the driver and its options in order' => $volume(1, 1, 1, ['ssh' => [$inspect('rclone', ['z' => "it's", 'a' => true, 'n' => 1.5, '7' => 'number', 'list' => ['x'], '' => 'empty'])], 'check' => fn (array $result) => expect($scripts($result))->toContain('--driver', '--opt')
            ->and($result['rows'])->toBe([])]),
        'volume: copies an NFS share' => $volume(1, 0, 1, ['ssh' => [$inspect('local', ['type' => 'nfs', 'o' => 'addr=192.0.2.9,rw', 'device' => ':/export'])], 'check' => $runs('addr=192.0.2.9,rw', 'tar xzf')]),
        'volume: refuses an option name with an equals sign' => $volume(1, 1, 1, ['ssh' => [$inspect('local', ['o=bind' => 'x'])], 'outcome' => 'failed', 'check' => $nothing]),
        'volume: does not copy a bind mount' => $volume(1, 1, 1, ['ssh' => [$inspect('local', ['type' => 'nfs', 'o' => 'rw, bind', 'device' => '/srv/data'])], 'check' => fn (array $result) => expect($scripts($result))->toContain('docker volume create')->not->toContain('/srv/data', 'docker run')
            ->and($result['rows'])->toHaveKey('local_persistent_volumes')]),
        'volume: does not copy a host device to another server' => $volume(1, 2, 1, ['ssh' => [$inspect('local', ['device' => '/dev/sdb1'])], 'check' => fn (array $result) => expect($scripts($result))->not->toContain('docker run')]),
        'volume: copies to another server' => $volume(1, 0, 2, ['ssh' => [$plain], 'check' => $runs('tar czf', 'tar xzf', "rm -rf '/data/coolify/clone/old-2'")]),
        'volume: copies the same name to another server' => $volume(1, 0, 2, ['args' => ['targetVolume' => 'old-2'], 'ssh' => [$plain], 'check' => $runs('tar xzf')]),
        'volume: copies between servers with non-root users' => $volume(2, 3, 2, ['ssh' => [$plain, $temporary], 'check' => $runs('sudo', "'ops'", '/var/tmp/coolify-clone.AbCdEf1234')]),
        'volume: copies from root to a non-root user' => $volume(1, 2, 2, ['ssh' => [$plain, $temporary]]),
        'volume: refuses an unexpected temporary directory' => $volume(2, 1, 2, ['ssh' => [$plain, ['match' => 'mktemp', 'stdout' => '/etc']], 'outcome' => 'failed']),
        'volume: removes the directory when its owner cannot change' => $volume(2, 1, 2, ['ssh' => [$plain, $temporary, $fails('chown')], 'outcome' => 'failed', 'check' => $runs('rm -rf')]),
        'volume: refuses a name that is a path for root' => $volume(1, 0, 2, ['args' => ['sourceVolume' => '../etc'], 'ssh' => [$plain], 'outcome' => 'failed']),
        'volume: cleans up after a failed download' => $volume(1, 0, 2, ['ssh' => [$plain, ['match' => 'volume-data.tar.gz /', 'exit_code' => 1, 'stderr' => 'no space left on device']], 'outcome' => 'failed', 'check' => $runs("rm -rf '/data/coolify/clone/old-2'", "rm -rf '/data/coolify/clone/new-2'")]),
        'volume: cleans up after a failed copy' => $volume(1, 0, 2, ['ssh' => [$plain, $fails('tar xzf')], 'outcome' => 'failed', 'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('local_persistent_volumes')]),
        'volume: fails when the inspection fails' => $volume(1, 1, 1, ['ssh' => [$fails('docker volume inspect')], 'outcome' => 'failed']),
        'volume: a renamed volume keeps its Compose options' => $volume(1, 1, 1, ['args' => ['targetVolume' => 'other'], 'ssh' => [$plain], 'check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        'volume: works with a deleted server' => $volume(1, 0, 1, ['ssh' => [$plain], 'before' => fn () => DB::table('servers')->where('id', 1)->update(['deleted_at' => now()])]),

        'path: copies on one server' => $path(1, 1, "/srv/it's", '/srv/new/data/', ['check' => $runs('cp -a /source/. /target/')]),
        'path: copies on one server with a non-root user' => $path(2, 2, '/srv/a', '/srv/b', ['check' => $runs('sudo')]),
        'path: the same path on one server is no copy' => $path(1, 1, '/srv/a', '/srv/a', ['check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])]),
        'path: copies to another server' => $path(1, 0, '/srv/a', '/srv/a', ['check' => $runs('test -e', 'tar xzf /clone/hostpath-data.tar.gz', 'rm -rf')]),
        'path: copies between servers with non-root users' => $path(2, 3, '/srv/a', '/a', ['ssh' => [$temporary]]),
        'path: fails without the source' => $path(1, 0, '/srv/a', '/srv/a', ['ssh' => [$fails('test -e')], 'outcome' => 'failed']),
        'path: cleans up after a failed upload' => $path(1, 2, '/srv/a', '/srv/a', ['ssh' => [$temporary, ['match' => 'scp', 'host' => '192.0.2.12', 'exit_code' => 1, 'stderr' => 'disk full']], 'outcome' => 'failed', 'check' => $runs('rm -rf')]),

        'migration: moves an application' => $finalize('Application', ['check' => $moved('applications')]),
        'migration: moves an application with its own labels' => $finalize('Application', ['before' => fn () => DB::table('application_settings')->update(['is_container_label_readonly_enabled' => false]), 'check' => $moved('applications')]),
        'migration: keeps the labels without a proxy' => $finalize('Application', ['before' => fn () => DB::table('servers')->update(['proxy' => json_encode(['type' => 'NONE'])])]),
        'migration: moves an application to a swarm' => $finalize('Application', network: 60),
        'migration: moves a deleted application' => $finalize('Application', ['before' => fn () => DB::table('applications')->update(['deleted_at' => now()]), 'check' => $moved('applications')]),
        'migration: moves a database' => $finalize('StandalonePostgresql', ['check' => $moved('standalone_postgresqls')]),
        'migration: moves a service' => $finalize('Service', ['check' => $moved('services')]),
        'migration: a second run changes nothing more' => $finalize('Service', ['before' => fn () => DB::table('services')->update(['destination_id' => 50, 'server_id' => 2])]),
    ],
];
