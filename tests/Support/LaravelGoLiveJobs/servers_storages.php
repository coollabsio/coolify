<?php

use App\Jobs\ServerFilesFromServerJob;
use App\Jobs\ServerStorageSaveJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/** Changes the storage of the case. The storages have ids from 1, and each belongs to app 1 without a Compose file. */
$volume = fn (array $values, string $class = Application::class, int $id = 1, int $row = 1): LocalFileVolume => LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate([
    'id' => $row, 'uuid' => "volume-$row", 'resource_type' => $class, 'resource_id' => $id, 'fs_path' => "/data/coolify/applications/app-1/file-$row.conf", 'mount_path' => "/etc/file-$row.conf", ...$values,
]));
$state = fn (string ...$states): array => ['match' => 'empty-directory', 'stdout' => implode("\n", array_map(fn (int $i, string $state): string => ($i + 1).":$state", array_keys($states), $states))."\n"];
$inside = ['match' => 'readlink -f', 'stdout' => "OK\n"];
$notLinked = ['match' => 'test -L', 'stdout' => "OK\n"];

$save = fn (array $values, array $ssh, array $case = [], string $class = Application::class, int $id = 1): array => $case + [
    'job' => ServerStorageSaveJob::class,
    'args' => ['localFileVolume' => ['model' => 'LocalFileVolume', 'id' => 1]],
    'outcome' => 'done',
    'ssh' => $ssh,
    'before' => function () use ($volume, $values, $class, $id) {
        Cache::flush();
        $volume($values, $class, $id);
    },
];
$failed = ['outcome' => 'failed'];

/** One run for the storages of a resource, with the state of each on the server. */
$refresh = fn (array $volumes, array $ssh, array $case = [], string $class = Application::class, int $id = 1): array => $case + [
    'job' => ServerFilesFromServerJob::class,
    'args' => ['resource' => ['model' => class_basename($class), 'id' => $id]],
    'outcome' => 'done',
    'ssh' => $ssh,
    'before' => function () use ($volume, $volumes, $class, $id) {
        Cache::flush();
        foreach ($volumes as $index => $values) {
            $volume($values, $class, $id, $index + 1);
        }
    },
];

return [
    // These jobs must change nothing.
    'idle' => [
        'save a detached storage',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        Team::factory()->create(['id' => 0]);
        $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => 0])->id]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        // 1 has a non-root user.
        foreach ([0 => 'root', 1 => 'deploy', 2 => 'root'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server $id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'server_role' => 'deployment']);
        $docker = fn (int $server): int => StandaloneDocker::where('server_id', $server)->value('id');
        $place = fn (int $server): array => ['environment_id' => $environment->id, 'destination_id' => $docker($server), 'destination_type' => StandaloneDocker::class];
        // 1 runs as a non-root user, 2 as root, 3 on two servers.
        foreach ([1 => 1, 2 => 2, 3 => 1] as $id => $server) {
            Application::factory()->create(['id' => $id, 'uuid' => "app-$id", 'name' => "app $id", ...$place($server)]);
        }
        DB::table('additional_destinations')->insert(['application_id' => 3, 'server_id' => 2, 'standalone_docker_id' => $docker(2), 'status' => 'running:healthy']);
        $service = Service::factory()->create(['id' => 1, 'uuid' => 'service-1', 'server_id' => 1, 'docker_compose_raw' => "services:\n  api:\n    image: nginx\n    volumes:\n      - './api.conf:/etc/api.conf'\n  db:\n    image: postgres\n", ...$place(1)]);
        ServiceApplication::forceCreate(['id' => 1, 'service_id' => $service->id, 'uuid' => 'part-api', 'name' => 'api']);
        ServiceDatabase::forceCreate(['id' => 1, 'service_id' => $service->id, 'uuid' => 'part-db', 'name' => 'db']);
        StandalonePostgresql::forceCreate(['id' => 1, 'uuid' => 'postgres-1', 'name' => 'postgres 1', 'postgres_password' => 'p', ...$place(1)]);
    },

    'cases' => [
        'save a new file with a non-root user' => $save(['content' => "a='1'\n", 'chmod' => '640', 'chown' => '1000:1000'], [$inside, $state('missing')]),
        'save a file that exists as root' => $save(['content' => 'x', 'fs_path' => './conf/app.conf'], [$inside, $state('file')], [], Application::class, 2),
        'save a file without content' => $save(['content' => null], [$inside, $state('missing')]),
        'save a file outside the resource directory' => $save(['content' => 'x', 'fs_path' => '/etc/app.conf'], [$notLinked, $state('file')]),
        'save a file through a symbolic link' => $save(['content' => 'x', 'fs_path' => '/etc/app.conf'], [['match' => 'test -L', 'stdout' => 'LINK']], $failed),
        'save a file that leaves the resource directory' => $save(['content' => 'x'], [], $failed),
        'save a file with a home path' => $save(['content' => 'x', 'fs_path' => '~/app.conf'], [], $failed),
        'save a file in the place of an empty directory' => $save(['content' => 'x'], [$inside, $state('empty-directory')]),
        'save a file in the place of a directory' => $save(['content' => 'x'], [$inside, $state('directory')], $failed),
        'save a file in the place of an empty directory outside' => $save(['content' => 'x', 'fs_path' => '/etc/app.conf'], [$notLinked, $state('empty-directory')], $failed),
        'save a file at a special file' => $save(['content' => 'x'], [$inside, $state('other')], $failed),
        'save a file when the state is unknown' => $save(['content' => 'x'], [$inside], $failed),
        'save a directory' => $save(['is_directory' => true], [$inside, $state('missing')]),
        'save a directory that exists' => $save(['is_directory' => true], [$inside, $state('directory')]),
        'save a directory outside the resource directory' => $save(['is_directory' => true, 'fs_path' => '/srv/data'], [$state('missing')]),
        'save a directory where a file is' => $save(['is_directory' => true], [$inside, $state('file'), ['match' => 'stat -c', 'stdout' => '5'], ['match' => 'head -c', 'stdout' => 'hello']], $failed),
        'save a pending directory where a file is' => $save(['is_directory' => true, 'pending_initialization' => true], [$inside, $state('file'), ['match' => 'stat -c', 'stdout' => '5'], ['match' => 'head -c', 'stdout' => 'hello']]),
        'save a pending directory where a binary file is' => $save(['is_directory' => true, 'pending_initialization' => true], [$inside, $state('file'), ['match' => 'stat -c', 'stdout' => '5'], ['match' => 'head -c', 'stdout' => "a\x01b"]]),
        'save a pending directory where a large file is' => $save(['is_directory' => true, 'pending_initialization' => true], [$inside, $state('file'), ['match' => 'stat -c', 'stdout' => '9999999']]),
        'save a binary file that is on the server' => $save(['content' => '[binary file]', 'chmod' => '600'], [$inside, $state('file')]),
        'save a binary file that is missing' => $save(['content' => '[binary file]'], [$inside, $state('missing')]),
        'save a large file in the place of an empty directory' => $save(['content' => '[file too large to display]'], [$inside, $state('empty-directory')]),
        'save clears the pending state' => $save(['content' => 'x', 'pending_initialization' => true], [$inside, $state('missing')]),
        'save a host file' => $save(['is_host_file' => true, 'pending_initialization' => true], []),
        'save a detached storage' => $save(['compose_status' => 'detached', 'content' => 'x'], []),
        'save on two servers' => $save(['content' => 'x', 'fs_path' => '/data/coolify/applications/app-3/a'], [$inside, $state('missing')], [], Application::class, 3),
        'save on two servers when the first fails' => $save(['content' => 'x', 'fs_path' => '/data/coolify/applications/app-3/a'], [['match' => 'base64 -d', 'host' => '192.0.2.11', 'exit_code' => 1, 'stderr' => 'No space left on device'], $inside, $state('missing')], $failed, Application::class, 3),
        'save a mount of the Compose file' => $save(['content' => 'x', 'fs_path' => '/srv/api.conf', 'mount_path' => '/etc/api.conf', 'pending_initialization' => true], [$state('missing')], [], ServiceApplication::class),
        'save a file of a service database' => $save(['content' => 'x', 'fs_path' => './db.conf'], [$inside, $state('missing')], [], ServiceDatabase::class),
        'save a file of a standalone database' => $save(['content' => 'x', 'fs_path' => '/data/coolify/databases/postgres-1/a.conf'], [$inside, $state('missing')], [], StandalonePostgresql::class),
        'save a storage without its resource' => $save(['content' => 'x'], [], $failed, Application::class, 99),
        'save when the connection fails' => $save(['content' => 'x'], [['match' => '', 'exit_code' => 255, 'stderr' => 'ssh: connect to host 192.0.2.11 port 22: Connection refused']], $failed),

        'files of a resource without storages' => $refresh([], []),
        'files that exist' => $refresh([['content' => 'x', 'is_directory' => true], ['content' => null], ['content' => 'old', 'is_based_on_git' => true], ['content' => null, 'fs_path' => '/etc/secret']],
            [$state('file', 'file', 'file', 'file'), $inside, ['match' => 'test -f', 'stdout' => 'OK'], ['match' => 'stat -c', 'stdout' => '5'], ['match' => 'head -c', 'stdout' => "new\n"]]),
        'files that cannot be read' => $refresh([['content' => null], ['content' => 'x']], [$state('file', 'file'), $inside, ['match' => 'test -f', 'exit_code' => 1, 'stderr' => 'boom']]),
        'files of the repository that cannot be read' => $refresh([['content' => 'x', 'is_based_on_git' => true], ['content' => 'y', 'is_directory' => true]], [$state('file', 'file'), $inside, ['match' => 'test -f', 'exit_code' => 1, 'stderr' => 'boom']], $failed),
        'directories that exist' => $refresh([['content' => null], ['content' => 'x', 'is_directory' => true], ['content' => 'keep'], ['content' => 'write'], ['content' => 'out', 'fs_path' => '/etc/a']],
            [['match' => "/file-1.conf'\\'' '\\''/data", 'stdout' => "1:directory\n2:empty-directory\n3:directory\n4:empty-directory\n5:empty-directory\n"], $inside, $state('empty-directory')]),
        'missing storages' => $refresh([['content' => "a\n"], ['content' => ''], ['content' => null], ['content' => null, 'is_directory' => true], ['content' => 'x', 'fs_path' => '/etc/a'], ['content' => null, 'fs_path' => '/srv/a', 'is_directory' => true]],
            [$state('missing', 'missing', 'missing', 'missing', 'missing', 'missing'), $inside]),
        'missing storages as root' => $refresh([['content' => 'x', 'fs_path' => './a.conf'], ['content' => null, 'fs_path' => './dir', 'is_directory' => true]], [$state('missing', 'missing'), $inside], [], Application::class, 2),
        'missing storages behind a symbolic link' => $refresh([['content' => 'x'], ['content' => null]], [$state('missing', 'missing')]),
        'storages with an unknown state' => $refresh([['content' => 'x'], ['content' => null]], [$state('other')]),
        'storages that are skipped' => $refresh([['is_host_file' => true], ['content' => 'x', 'pending_initialization' => true], ['content' => 'x', 'compose_status' => 'detached'], ['content' => 'x', 'fs_path' => '~/a']], []),
        'storages of a service application' => $refresh([['content' => 'x', 'fs_path' => '/data/coolify/services/service-1/api.conf', 'mount_path' => '/etc/api.conf'], ['content' => null, 'fs_path' => './more']], [$state('missing', 'missing'), $inside], [], ServiceApplication::class),
        'storages of a service database' => $refresh([['content' => 'x', 'fs_path' => './db.conf']], [$state('missing'), $inside], [], ServiceDatabase::class),
        'storages when a write fails' => $refresh([['content' => 'x'], ['content' => 'y', 'is_directory' => true]], [$state('missing', 'file'), $inside, ['match' => 'base64 -d', 'exit_code' => 1, 'stderr' => 'No space left on device']], $failed),
        'storages of a missing resource' => $refresh([], [], ['outcome' => 'failed', 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['outside'])->each->toBeEmpty()], Application::class, 99),
    ],
];
