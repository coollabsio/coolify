<?php

use App\Actions\ResourceStorage\FileStorageMount;
use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneSqlite;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

const DATA_STORAGE_PAGES = ['application' => DATA_PATHS['application'].'/persistent-storage', 'service' => DATA_PATHS['service'].'/storages', 'database' => DATA_PATHS['database'].'/persistent-storage'];

const DATA_STORAGE_COMPOSE = <<<'YAML'
services:
  web:
    image: nginx
    volumes:
      - data:/data
      - shared:/shared
      - legacy:/legacy
      - driver:/driver
      - ${HOME_DIR}/config:/config
      - ./settings.yml:/etc/settings.yml:ro
      - type: volume
        source: long
        target: ${LONG_PATH:-/long}
      - type: bind
        source: ./conf
        target: /conf
  db:
    image: postgres:16
    volumes:
      - data:/var/lib/postgresql/data
      - named:/named
volumes:
  data: {}
  long: {}
  driver:
    driver: local
    driver_opts: {type: nfs}
  shared:
    external: true
    name: ${SHARED_NAME:-team-shared}
  legacy:
    external: true
  named:
    external: {name: other-volume}
YAML;

/** The owner of the storages: the class and the ID. @return array{0: string, 1: int} */
function dataStorageOwner(string $type): array
{
    return $type === 'service' ? [ServiceApplication::class, (int) DB::table('service_applications')->where('uuid', 'part-web')->value('id')] : [DATA_MODELS[$type][2], dataId($type)];
}

function dataStorageTarget(string $type): string
{
    return $type === 'service' ? 'application:'.dataStorageOwner($type)[1] : 'self';
}

function dataVolume(string $uuid, array $row): int
{
    return DB::table('local_persistent_volumes')->insertGetId(['uuid' => $uuid, 'name' => $uuid, 'mount_path' => "/$uuid", ...DATA_STAMPS, ...$row]);
}

function dataMount(string $uuid, array $row): int
{
    $row += ['fs_path' => "/srv/$uuid"];
    if (isset($row['content'])) {
        $row['content'] = Crypt::encryptString($row['content']);
    }

    return DB::table('local_file_volumes')->insertGetId(['uuid' => $uuid, 'fs_path_hash' => hash('sha256', $row['fs_path']), 'mount_path' => "/$uuid", 'is_directory' => false, 'is_host_file' => false, ...DATA_STAMPS, ...$row]);
}

/** Volumes, files and directories of each kind. */
function dataStorages(string $type, bool $compose = false): void
{
    dataRunning();
    if ($compose && $type === 'application') {
        DB::table('applications')->where('uuid', 'app-shop')->update(['build_pack' => 'dockercompose', 'docker_compose_raw' => DATA_STORAGE_COMPOSE, 'docker_compose' => DATA_STORAGE_COMPOSE, 'compose_parsing_version' => '5']);
    }
    if ($type === 'service') {
        DB::table('services')->where('uuid', 'service-shop')->update(['docker_compose_raw' => DATA_STORAGE_COMPOSE, 'docker_compose' => DATA_STORAGE_COMPOSE, 'compose_parsing_version' => '5']);
    }
    [$class, $id] = dataStorageOwner($type);
    $owner = ['resource_type' => $class, 'resource_id' => $id];
    [, $uuid] = DATA_MODELS[$type];
    $base = '/data/coolify/'.['application' => 'applications', 'service' => 'services', 'database' => 'databases'][$type]."/$uuid";
    $volumes = ['data' => ['/data'], 'long' => ['/long'], 'legacy' => ['/legacy'], 'driver' => ['/driver', ['ignores_compose_driver_options' => true]], 'stale' => ['/gone'], 'home-dirconfig' => ['/config'], 'data-pr-7' => ['/data']];
    foreach ($volumes as $name => $volume) {
        dataVolume("volume-$name", ['name' => "{$uuid}_$name", 'mount_path' => $volume[0], ...$owner, ...($volume[1] ?? [])]);
    }
    dataVolume('volume-host', ['name' => 'host', 'mount_path' => '/host', 'host_path' => '/srv/<host>', 'is_preview_suffix_enabled' => false, ...$owner]);
    dataVolume('volume-external', ['name' => 'team-shared', 'mount_path' => '/shared', 'is_external' => true, ...$owner]);
    dataVolume('volume-foreign', ['name' => 'foreign', 'resource_type' => $class, 'resource_id' => 999]);
    dataMount('file-plain', ['fs_path' => "$base/app.YAML", 'content' => "a: <b>\nÄ/\"x\"\n", ...$owner]);
    dataMount('file-settings', ['fs_path' => "$base/settings.yml", 'mount_path' => '/etc/settings.yml', 'content' => 'x', 'is_based_on_git' => true, 'compose_status' => 'active', ...$owner]);
    dataMount('file-outside', ['fs_path' => '/etc/passwd', 'content' => null, ...$owner]);
    dataMount('file-host', ['fs_path' => '/etc/hosts', 'is_host_file' => true, ...$owner]);
    dataMount('file-binary', ['fs_path' => "$base/bin", 'content' => '[binary file]', ...$owner]);
    dataMount('file-large', ['fs_path' => "$base/large", 'content' => '[file too large to display]', ...$owner]);
    dataMount('file-detached', ['fs_path' => "$base/old", 'content' => 'old', 'compose_status' => 'detached', ...$owner]);
    dataMount('file-variable', ['fs_path' => "$base/kept", 'content' => 'kept', 'variable_fs_path' => '${HOME_DIR}/new', ...$owner]);
    dataMount('directory-conf', ['fs_path' => "$base/conf", 'mount_path' => '/conf', 'is_directory' => true, 'content' => 'never shown', ...$owner]);
    dataMount('directory-out', ['fs_path' => '/srv/out', 'is_directory' => true, 'is_preview_suffix_enabled' => false, ...$owner]);
    dataMount('file-foreign', ['resource_type' => $class, 'resource_id' => 999, 'content' => 'secret']);
    foreach ([['volume-data', LocalPersistentVolume::class, 'local_persistent_volumes', true], ['directory-conf', LocalFileVolume::class, 'local_file_volumes', true], ['directory-out', LocalFileVolume::class, 'local_file_volumes', false]] as [$name, $morph, $table, $enabled]) {
        DB::table('scheduled_volume_backups')->insert(['uuid' => "backup-$name", 'enabled' => $enabled, 'save_s3' => $enabled, 'frequency' => 'daily', 'backupable_type' => $morph, 'backupable_id' => DB::table($table)->where('uuid', $name)->value('id'), 'team_id' => dataTeam(), ...DATA_STAMPS]);
    }
    if ($type !== 'database') {
        DB::table('environment_variables')->insert(['uuid' => 'home-dir', 'key' => 'HOME_DIR', 'value' => Crypt::encrypt('/srv/home'), 'is_preview' => false, 'is_runtime' => true, 'resourceable_type' => DATA_MODELS[$type][2], 'resourceable_id' => dataId($type), ...DATA_STAMPS]);
    }
}

function dataFileID(string $uuid): int
{
    return (int) DB::table('local_file_volumes')->where('uuid', $uuid)->value('id');
}

function dataVolumeID(string $uuid): int
{
    return (int) DB::table('local_persistent_volumes')->where('uuid', $uuid)->value('id');
}

/** @return array<string, mixed> the fields of the file editor with the version that PHP gives */
function dataFileForm(string $type, string $uuid, array $changes = []): array
{
    $file = LocalFileVolume::query()->firstWhere('uuid', $uuid);

    return $changes + ['target' => dataStorageTarget($type), 'id' => $file->id, 'loadedVersion' => FileStorageMount::savedVersion($file), 'content' => "new: 'line'\n\$x\n", 'isBasedOnGit' => false, 'isPreviewSuffixEnabled' => true];
}

function dataStoragePost(LaravelGoWebBrowser $browser, string $type, string $action, array $body = []): LaravelGoWebReply
{
    return dataPost($browser, DATA_PATHS[$type]."/persistent-storage/$action", $body + ['target' => dataStorageTarget($type)]);
}

/** The answers of a server without a surprise. */
function dataStorageRules(array $rules = []): array
{
    return [...$rules, ...optionalReplies([['match' => 'readlink -f', 'stdout' => "OK\n"], ['match' => 'test -L', 'stdout' => "OK\n"], ['match' => 'test -f', 'stdout' => "OK\n"], ['match' => 'empty-directory', 'stdout' => "1:missing\n"]])];
}

describe('the storage page', function () {
    it('shows the storages', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            $browser->login($user);
            $browser->visit(DATA_STORAGE_PAGES[$type]);
            dataStorages($type, true);
            $browser->visit(DATA_STORAGE_PAGES[$type]);
        });
    })->with(['owner', 'member', 'granted', 'root', 'undecided'])->with(['application', 'service', 'database']);

    it('shows an application without a Compose file', function (array $changes) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($changes) {
            dataStorages('application');
            DB::table('applications')->where('uuid', 'app-shop')->update(['updated_at' => '2026-01-01', ...$changes]);
            $browser->login('owner');
            $browser->visit(DATA_STORAGE_PAGES['application']);
        });
    })->with([
        'git' => [[]], 'image' => [['build_pack' => 'dockerimage']], 'Dockerfile' => [['dockerfile' => 'FROM nginx']], 'old parser' => [['build_pack' => 'dockercompose', 'compose_parsing_version' => '2', 'docker_compose_raw' => DATA_STORAGE_COMPOSE]],
        'broken file' => [['build_pack' => 'dockercompose', 'compose_parsing_version' => '5', 'docker_compose_raw' => "services:\n  web:\n    volumes: [}"]],
        'no volumes' => [['build_pack' => 'dockercompose', 'compose_parsing_version' => '5', 'docker_compose_raw' => "services:\n  web:\n    image: nginx\n    volumes:\n"]],
        'odd name' => [['name' => '日本', 'git_repository' => '']],
    ]);

    it('shows the storages of a service database and of a SQLite volume', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            dataStorages('service');
            $database = ['resource_type' => ServiceDatabase::class, 'resource_id' => DB::table('service_databases')->where('uuid', 'part-db')->value('id')];
            $directory = dataMount('directory-dumps', ['fs_path' => '/data/coolify/applications/service-shop/dumps', 'is_directory' => true, ...$database]);
            DB::table('scheduled_volume_backups')->insert(['uuid' => 'backup-dumps', 'enabled' => true, 'frequency' => 'daily', 'backupable_type' => LocalFileVolume::class, 'backupable_id' => $directory, 'team_id' => dataTeam(), ...DATA_STAMPS]);
            $sqlite = DB::table('standalone_sqlites')->insertGetId(['uuid' => 'sqlite-shop', 'name' => 'Lite <db>', 'image' => 'peakimages/sqlite:3.53.4-v0.1.0', 'environment_id' => DB::table('environments')->where('uuid', 'env-staging')->value('id'), 'destination_type' => 'App\Models\StandaloneDocker', 'destination_id' => DB::table('standalone_dockers')->value('id'), ...DATA_STAMPS]);
            dataVolume('volume-lite', ['resource_type' => StandaloneSqlite::class, 'resource_id' => $sqlite]);
            dataVolume('volume-linked', ['name' => 'volume-lite', 'mount_path' => '/lite', 'standalone_sqlite_id' => $sqlite, 'is_external' => true, 'resource_type' => Application::class, 'resource_id' => dataId('application')]);
            $browser->login('owner');
            $browser->visit(DATA_STORAGE_PAGES['service']);
            $browser->visit(DATA_STORAGE_PAGES['application']);
            $browser->visit('/project/project-shop/environment/env-staging/database/sqlite-shop/persistent-storage');
            dataStoragePost($browser, 'application', 'volume-delete', ['id' => dataVolumeID('volume-linked'), 'password' => LARAVEL_GO_WEB_PASSWORD]);
        });
    });
});

describe('storage volumes', function () {
    it('adds a volume', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            dataStorages($type);
            $browser->login($user);
            $browser->outside([['match' => 'docker volume ls', 'stdout' => "zeta\r\ncoolify-db\nCOOLIFY\ncoolifyish\nbad name\nteam-shared\nalpha\nzeta\n"]]);
            dataStoragePost($browser, $type, 'add-volume', ['name' => 'uploads', 'mount_path' => ' /var/uploads ']);
            dataStoragePost($browser, $type, 'add-volume', ['name' => 'uploads', 'mount_path' => '/other']);
            dataStoragePost($browser, $type, 'existing-volumes');
            dataStoragePost($browser, $type, 'add-volume', ['existing_volume' => 'zeta', 'name' => 'ignored', 'mount_path' => '/zeta']);
            dataStoragePost($browser, $type, 'add-volume', ['existing_volume' => 'team-shared', 'mount_path' => '/zeta']);
        });
    })->with(['owner', 'member', 'granted'])->with(['application', 'service', 'database']);

    it('refuses a wrong volume', function (array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form) {
            dataStorages('application');
            $browser->login('owner');
            $browser->outside([['match' => 'docker volume ls', 'stderr' => 'no <docker>', 'exit_code' => 1]]);
            dataStoragePost($browser, 'application', 'add-volume', $form);
        });
    })->with([
        'empty' => [[]], 'name' => [['name' => '-rf', 'mount_path' => '/x']], 'path' => [['name' => 'x', 'mount_path' => 'x']], 'parent' => [['name' => 'x', 'mount_path' => '/a/../b']],
        'shell' => [['name' => 'x;id', 'mount_path' => '/$(id)']], 'long' => [['name' => str_repeat('x', 256), 'mount_path' => '/'.str_repeat('x', 256)]], 'no answer' => [['existing_volume' => 'x', 'mount_path' => '/x']],
        'foreign target' => [['name' => 'x', 'mount_path' => '/x', 'target' => 'application:1']], 'list' => [['name' => ['x'], 'mount_path' => ['/x']]],
    ]);

    it('refuses a volume for an application on more servers', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            dataStorages('application');
            DB::table('additional_destinations')->insert(['application_id' => dataId('application'), 'server_id' => DB::table('servers')->max('id'), 'standalone_docker_id' => DB::table('standalone_dockers')->max('id'), ...DATA_STAMPS]);
            $browser->login('owner');
            $browser->visit(DATA_STORAGE_PAGES['application']);
            dataStoragePost($browser, 'application', 'add-volume', ['name' => 'x', 'mount_path' => '/x']);
        });
    });

    it('finds the target only in the service', function (string $target) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($target) {
            dataStorages('service');
            $browser->login('owner');
            dataStoragePost($browser, 'service', 'add-volume', ['name' => 'x', 'mount_path' => '/x', 'target' => $target]);
        });
    })->with(['self', 'application:', 'application:99', 'database:x', 'service:1', 'application:1:2', 'application:-1', '']);

    it('changes volumes', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            dataStorages($type, true);
            $browser->login($user);
            $row = fn (string $uuid, array $changes = []): array => $changes + ['id' => dataVolumeID($uuid), 'name' => DB::table('local_persistent_volumes')->where('uuid', $uuid)->value('name'), 'mountPath' => '/moved', 'isPreviewSuffixEnabled' => true];
            dataStoragePost($browser, $type, 'volume-update', ['forms' => [$row('volume-stale'), $row('volume-host', ['name' => 'renamed']), $row('volume-legacy')]]);
            dataStoragePost($browser, $type, 'volume-update', ['forms' => [$row('volume-host', ['name' => 'renamed'])], 'confirmedRename' => ['storageId' => dataVolumeID('volume-host'), 'from' => 'host', 'to' => 'other']]);
            dataStoragePost($browser, $type, 'volume-update', ['forms' => [$row('volume-host', ['name' => 'renamed'])], 'confirmedRename' => ['storageId' => dataVolumeID('volume-host'), 'from' => 'host', 'to' => 'renamed']]);
            dataStoragePost($browser, $type, 'volume-update', ['forms' => [$row('volume-external', ['name' => 'renamed'])]]);
            dataStoragePost($browser, $type, 'volume-update', ['forms' => [$row('volume-stale', ['mountPath' => '/kept']), $row('volume-foreign')]]);
            dataStoragePost($browser, $type, 'volume-preview-suffix', ['id' => dataVolumeID('volume-data'), 'isPreviewSuffixEnabled' => false]);
            dataStoragePost($browser, $type, 'volume-preview-suffix', ['id' => dataVolumeID('volume-foreign'), 'isPreviewSuffixEnabled' => false]);
            foreach ([['forms' => []], ['forms' => [['id' => 'x', 'name' => 'a b', 'mountPath' => '../x', 'isPreviewSuffixEnabled' => 'maybe'], []]], ['forms' => 'x'], []] as $form) {
                dataStoragePost($browser, $type, 'volume-update', $form);
                dataStoragePost($browser, $type, 'volume-preview-suffix', $form);
            }
        });
    })->with(['owner', 'member'])->with(['application', 'service', 'database']);

    it('changes the volumes of a git application', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            dataStorages('application');
            $browser->login('owner');
            $id = dataVolumeID('volume-host');
            foreach (['other', 'renamed'] as $to) {
                dataStoragePost($browser, 'application', 'volume-update', ['forms' => [['id' => $id, 'name' => 'renamed', 'mountPath' => '/x', 'isPreviewSuffixEnabled' => true]], 'confirmedRename' => ['storageId' => (string) $id, 'from' => 'host', 'to' => $to]]);
            }
        });
    });

    it('deletes a volume', function (string $user, string $type, string $host) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $host) {
            dataStorages($type, true);
            DB::table('servers')->update(['user' => $host]);
            $browser->login($user);
            $delete = fn (string $uuid, array $form = []) => dataStoragePost($browser, $type, 'volume-delete', $form + ['id' => dataVolumeID($uuid), 'password' => LARAVEL_GO_WEB_PASSWORD, 'selectedActions' => ['deleteDockerVolume']]);
            $delete('volume-long', ['password' => 'wrong']);
            $delete('volume-foreign');
            foreach (['volume-long', 'volume-data', 'volume-driver', 'volume-external'] as $uuid) {
                $delete($uuid);
            }
            $delete('volume-legacy', ['selectedActions' => []]);
            $browser->outside([['match' => 'docker volume rm', 'stderr' => 'volume is in <use>', 'exit_code' => 1]]);
            $delete('volume-stale');
            $browser->outside();
            $delete('volume-stale');
            $delete('volume-stale', ['id' => 'x', 'selectedActions' => 'x']);
        });
    })->with([['owner', 'application', 'root'], ['owner', 'service', 'deploy'], ['owner', 'database', 'root'], ['member', 'application', 'root'], ['granted', 'database', 'root']]);

    it('finds the containers of a stale volume', function (string $type, array $answer) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $answer) {
            $browser->login('owner');
            dataRunning();
            dataStoragePost($browser, $type, 'volume-usage');
            DB::table('service_applications')->delete();
            DB::table('service_databases')->delete();
            dataStorages($type, true);
            $browser->outside([['match' => 'docker ps -a'] + $answer]);
            dataStoragePost($browser, $type, 'volume-usage');
        });
    })->with(['application', 'service'])->with([
        'containers' => [['stdout' => "one app-shop_stale,service-shop_stale,x\ntwo x\n\nthree service-shop_stale,app-shop_stale\n"]], 'failure' => [['stderr' => 'x', 'exit_code' => 1]],
    ]);
});

describe('storage files', function () {
    it('adds files and directories', function (string $user, string $type, string $host = 'root') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $host) {
            dataStorages($type);
            DB::table('servers')->update(['user' => $host]);
            $browser->login($user);
            $browser->outside(dataStorageRules());
            dataStoragePost($browser, $type, 'add-file', ['file_storage_path' => 'etc//new.conf', 'file_storage_content' => "it's <new>"]);
            dataStoragePost($browser, $type, 'add-file', ['file_storage_path' => '/etc/a.conf', 'file_storage_source' => './sub/a.conf']);
            dataStoragePost($browser, $type, 'add-file', ['file_storage_path' => '/etc/b.conf', 'file_storage_source' => '/srv/b.conf', 'file_storage_content' => '']);
            dataStoragePost($browser, $type, 'add-directory', ['file_storage_directory_source' => '/srv/dir/', 'file_storage_directory_destination' => '/dir']);
            dataStoragePost($browser, $type, 'add-directory', ['file_storage_directory_source' => 'inside', 'file_storage_directory_destination' => '/inside']);
            dataStoragePost($browser, $type, 'add-host-file', ['host_file_storage_source' => '/etc//timezone', 'host_file_storage_destination' => '/etc/timezone']);
        });
    })->with([['owner', 'application'], ['owner', 'service', 'deploy'], ['owner', 'database'], ['member', 'application'], ['granted', 'application']]);

    it('refuses unsafe paths', function (string $source, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($source, $path) {
            dataStorages('application');
            $browser->login('owner');
            $browser->outside(dataStorageRules([['match' => 'readlink -f', 'stdout' => "NOK\n"], ['match' => 'test -L', 'stdout' => "LINK\n"]]));
            dataStoragePost($browser, 'application', 'add-file', ['file_storage_path' => $path, 'file_storage_source' => $source]);
            dataStoragePost($browser, 'application', 'add-directory', ['file_storage_directory_source' => $source, 'file_storage_directory_destination' => $path]);
            dataStoragePost($browser, 'application', 'add-host-file', ['host_file_storage_source' => $source, 'host_file_storage_destination' => $path === '' ? '' : $path.'h']);
        });
    })->with([
        'links' => ['./link', '/x'], 'link outside' => ['/srv/link', '/x'], 'parent' => ['../../../etc/passwd', '/x'], 'parent target' => ['/srv/x', '/../x'], 'command' => ['/srv/$(id)', '/x'], 'quote' => ["/srv/it's", '/x'],
        'root' => ['/', '/'], 'home' => ['~/x', '/x'], 'backslash' => ['/srv/a\\b', '/x'], 'null byte' => ["/srv/a\0b", "/x\0"], 'empty' => ['', ''], 'dot' => ['/srv/./x', '/./x'], 'trailing' => ['/srv/x/', '/x/'],
    ]);

    it('saves a file', function (string $user, string $type, string $host = 'root') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $host) {
            dataStorages($type);
            DB::table('servers')->update(['user' => $host]);
            $browser->login($user);
            $browser->outside(dataStorageRules());
            foreach (['file-plain', 'file-outside', 'file-host', 'file-binary', 'file-large', 'file-detached', 'directory-conf'] as $uuid) {
                dataStoragePost($browser, $type, 'file-save', dataFileForm($type, $uuid));
                dataStoragePost($browser, $type, 'file-settings', dataFileForm($type, $uuid, ['isPreviewSuffixEnabled' => false, 'content' => null]));
            }
            foreach ([['loadedVersion' => 'old'], ['loadedVersion' => '', 'content' => ['x'], 'isBasedOnGit' => 'maybe', 'isPreviewSuffixEnabled' => null], ['id' => 'x'], ['id' => null], ['id' => dataFileID('file-foreign')]] as $changes) {
                dataStoragePost($browser, $type, 'file-save', dataFileForm($type, 'file-plain', $changes));
                dataStoragePost($browser, $type, 'file-settings', dataFileForm($type, 'file-plain', $changes));
            }
            $browser->outside([['match' => 'readlink -f', 'stdout' => "OK\n"], ['match' => 'base64 -d', 'stderr' => 'disk <full>', 'exit_code' => 1], ['match' => '', 'stderr' => 'broken', 'exit_code' => 1]]);
            dataStoragePost($browser, $type, 'file-save', dataFileForm($type, 'file-plain', ['content' => 'lost']));
        });
    })->with([['owner', 'application'], ['owner', 'service', 'deploy'], ['owner', 'database'], ['member', 'application'], ['granted', 'database']]);

    it('converts and loads files', function (string $user, string $type, string $host = 'root') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $host) {
            dataStorages($type, true);
            DB::table('servers')->update(['user' => $host]);
            DB::table('application_settings')->update(['is_preserve_repository_enabled' => true]);
            $browser->login($user);
            $rules = dataStorageRules([['match' => 'stat -c', 'stdout' => "12\n"], ['match' => 'head -c', 'stdout' => "from <server>\n"]]);
            foreach (['file-plain', 'file-settings', 'file-outside', 'file-host', 'file-detached', 'directory-conf', 'directory-out'] as $uuid) {
                foreach ([true, false] as $directory) {
                    $browser->outside($rules);
                    dataStoragePost($browser, $type, 'file-convert', ['id' => dataFileID($uuid), 'toDirectory' => $directory]);
                }
                $browser->outside($rules);
                dataStoragePost($browser, $type, 'file-load', ['id' => dataFileID($uuid)]);
            }
            dataStoragePost($browser, $type, 'file-convert', ['id' => dataFileID('file-plain')]);
            foreach ([['match' => 'stat -c', 'stdout' => "99999999\n"], ['match' => 'head -c', 'stdout' => "a\x01b"], ['match' => 'test -f', 'stdout' => "NOK\n"], ['match' => 'readlink -f', 'stdout' => "NOK\n"], ['match' => '', 'stderr' => 'no <route>', 'exit_code' => 1]] as $rule) {
                $browser->outside([$rule, ...$rules]);
                dataStoragePost($browser, $type, 'file-load', ['id' => dataFileID('file-binary')]);
            }
            dataStoragePost($browser, $type, 'file-convert', ['id' => dataFileID('file-binary'), 'toDirectory' => true]);
        });
    })->with([['owner', 'application'], ['owner', 'service', 'deploy'], ['owner', 'database'], ['member', 'service']]);

    it('deletes files', function (string $user, string $type, string $host = 'root') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $host) {
            dataStorages($type);
            DB::table('servers')->update(['user' => $host]);
            $browser->login($user);
            $browser->outside(dataStorageRules());
            $delete = fn (string $uuid, array $form = []) => dataStoragePost($browser, $type, 'file-delete', $form + ['id' => dataFileID($uuid), 'password' => LARAVEL_GO_WEB_PASSWORD, 'selectedActions' => ['permanently_delete']]);
            $delete('file-plain', ['password' => 'wrong']);
            $delete('file-plain', ['selectedActions' => [1]]);
            $delete('file-foreign');
            foreach (['file-plain', 'file-outside', 'file-host', 'file-detached', 'directory-conf'] as $uuid) {
                $delete($uuid);
            }
            DB::table('scheduled_volume_backups')->delete();
            $delete('file-settings', ['selectedActions' => []]);
            $browser->outside([['match' => 'readlink -f', 'stdout' => "NOK\n"], ['match' => '', 'stdout' => '']]);
            $delete('directory-conf');
            $browser->outside(dataStorageRules());
            $delete('directory-conf');
            $delete('directory-out');
        });
    })->with([['owner', 'application'], ['owner', 'service', 'deploy'], ['owner', 'database'], ['member', 'application'], ['granted', 'database']]);

    it('switches to the path of a variable', function (string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type) {
            dataStorages($type, true);
            $browser->login('owner');
            foreach (['file-variable', 'file-variable', 'file-plain', 'file-detached'] as $uuid) {
                dataStoragePost($browser, $type, 'file-variable-path', ['id' => dataFileID($uuid)]);
            }
        });
    })->with(['application', 'service']);

    it('refuses a request without a login, a token or a team', function (string $action) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action) {
            dataStorages('application');
            $form = ['target' => 'self', 'id' => dataFileID('file-plain')];
            dataPost($browser, DATA_PATHS['application']."/persistent-storage/$action", $form);
            $browser->login('root');
            dataPost($browser, DATA_PATHS['application']."/persistent-storage/$action", $form);
            $browser->cookies['XSRF-TOKEN-HTTP'] = 'x';
            dataPost($browser, DATA_PATHS['application']."/persistent-storage/$action", $form);
        });
    })->with(['add-volume', 'add-file', 'add-host-file', 'add-directory', 'volume-update', 'volume-preview-suffix', 'volume-delete', 'existing-volumes', 'volume-usage', 'file-save', 'file-settings', 'file-convert', 'file-load', 'file-delete', 'file-variable-path']);
});
