<?php

use App\Enums\BackupStorageType;
use App\Models\LocalPersistentVolume;
use App\Models\ServiceDatabase;
use App\Models\StandalonePostgresql;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

function dataTeam(): int
{
    return DB::table('projects')->where('uuid', 'project-shop')->value('team_id');
}

function dataStorage(string $uuid, array $more = []): int
{
    return DB::table('s3_storages')->insertGetId(['uuid' => $uuid, 'name' => "Storage $uuid", 'team_id' => dataTeam(), 'type' => BackupStorageType::S3->value, 'is_usable' => true, 'region' => 'us-east-1',
        'bucket' => "bucket-$uuid", 'endpoint' => 'https://s3.example.com', 'key' => Crypt::encryptString('key'), 'secret' => Crypt::encryptString('secret'), ...DATA_STAMPS, ...$more]);
}

/** A finished run of a database schedule. Returns the ID of the execution. */
function dataDatabaseBackup(array $execution = [], array $schedule = [], array $copies = []): int
{
    dataKey();
    $backup = DB::table('scheduled_database_backups')->insertGetId(['uuid' => 'schedule-nightly', 'enabled' => true, 'frequency' => 'daily', 'database_type' => StandalonePostgresql::class, 'database_id' => dataId('database'), 'team_id' => dataTeam(), ...DATA_STAMPS, ...$schedule]);
    $id = DB::table('scheduled_database_backup_executions')->insertGetId(['uuid' => 'execution-1', 'status' => 'success', 'filename' => "/data/coolify/backups/shop/it's $(id).dmp", 'size' => '9', 'scheduled_database_backup_id' => $backup, ...DATA_STAMPS, ...$execution]);
    foreach ($copies as $storage) {
        DB::table('database_backup_s3_replicas')->insert(['execution_id' => $id, 's3_storage_id' => $storage, 's3_uploaded' => true, 's3_storage_deleted' => false, ...DATA_STAMPS]);
    }

    return $id;
}

function dataVolumeBackup(array $execution = [], array $schedule = [], string $type = 'application'): int
{
    dataKey();
    $volume = DB::table('local_persistent_volumes')->insertGetId(['uuid' => 'volume-shop', 'name' => 'volume-shop', 'mount_path' => '/data', 'resource_type' => DATA_MODELS[$type][2], 'resource_id' => dataId($type), ...DATA_STAMPS]);
    $backup = DB::table('scheduled_volume_backups')->insertGetId(['uuid' => 'volume-nightly', 'enabled' => true, 'frequency' => 'daily', 'backupable_type' => LocalPersistentVolume::class, 'backupable_id' => $volume, 'team_id' => dataTeam(), ...DATA_STAMPS, ...$schedule]);

    return DB::table('scheduled_volume_backup_executions')->insertGetId(['uuid' => 'execution-2', 'status' => 'success', 'filename' => '/data/coolify/backups/volumes/shop.tar.gz', 'size' => 9, 'scheduled_volume_backup_id' => $backup, ...DATA_STAMPS, ...$execution]);
}

const DATA_STORED_FILE = [['match' => 'stat -c %s', 'stdout' => '9'], ['match' => 'cat --', 'stdout' => "a\0bäckup"]];

/** Compares a presigned link without its time and signature. The clock can tick between the start and the end of its lifetime. */
function dataSigned(LaravelGoWebBrowser $browser, LaravelGoWebReply $reply): void
{
    $link = parse_url((string) $reply->header('Location'));
    parse_str($link['query'] ?? '', $query);
    isset($query['X-Amz-Expires']) && $query['X-Amz-Expires'] = round($query['X-Amz-Expires'], -1);
    $browser->log[] = [$link['host'] ?? null, $link['path'] ?? null, array_diff_key($query, ['X-Amz-Date' => 1, 'X-Amz-Signature' => 1, 'X-Amz-Credential' => 1])];
}

describe('backup downloads', function () {
    it('come from the server', function (string $user, string $kind, string $login) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $kind, $login) {
            DB::table('servers')->update(['user' => $login]);
            $path = $kind === 'backup' ? '/download/backup/'.dataDatabaseBackup() : '/download/volume-backup/'.dataVolumeBackup();
            if ($user !== 'guest') {
                $browser->login($user);
            }
            $browser->outside(DATA_STORED_FILE);
            dataDownload($browser, $path);
            $browser->send('HEAD', $path, null);
        });
    })->with(['guest', 'owner', 'member', 'granted', 'undecided'])->with(['backup', 'volume-backup'])->with(['root', 'deploy']);

    it('answer for a file that is gone', function (string $kind, array $execution) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($kind, $execution) {
            $path = "/download/$kind/".($kind === 'backup' ? dataDatabaseBackup($execution, ['save_s3' => true, 'disable_local_backup' => true]) : dataVolumeBackup($execution));
            $browser->login('owner');
            foreach ([[], [['match' => 'stat -c', 'exit_code' => 1]], [['match' => 'stat -c', 'stdout' => 'x']]] as $rules) {
                $browser->outside($rules);
                dataDownload($browser, $path);
            }
            dataDownload($browser, "/download/$kind/x");
        });
    })->with(['backup', 'volume-backup'])->with([[[]], [['local_storage_deleted' => true]], [['filename' => null]]]);

    it('do not tell which backups of others exist', function (bool $member, string $kind) {
        // An intended difference: PHP has another answer for a missing backup and for a backup that the user cannot see.
        inGo(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($member, $kind) {
            $id = $kind === 'backup' ? dataDatabaseBackup() : dataVolumeBackup();
            // A member of the team without access to the resource, or a user of another team.
            DB::table('team_user')->where('user_id', $lab->ids['users']['granted'])
                ->update($member ? ['access' => json_encode([['scope' => 'project', 'uuid' => 'project-blog', 'levels' => ['read']]])] : ['team_id' => $lab->ids['teams']['garage'], 'access' => null]);
            $browser->login('granted');
            $facts = fn (LaravelGoWebReply $reply): array => [$reply->status, $reply->body];
            $foreign = $facts($browser->get("/download/$kind/$id"));
            expect($foreign)->toBe($facts($browser->get("/download/$kind/999999")))->and($foreign[0])->toBe(404);
        });
    })->with(['member' => true, 'other team' => false])->with(['backup', 'volume-backup']);

    it('are not found without their resource', function (Closure $change) {
        // An intended difference: PHP answers an error or a refusal, which tells that the backup exists.
        inGo(function (LaravelGoWebBrowser $browser) use ($change) {
            $paths = ['/download/backup/'.dataDatabaseBackup(), '/download/volume-backup/'.dataVolumeBackup()];
            $browser->login('owner');
            $change();
            expect(array_map(fn (string $path): int => $browser->get($path)->status, $paths))->toBe([404, 404]);
        });
    })->with([
        'deleted resources' => [fn () => [DB::table('applications')->update(['deleted_at' => '2026-01-01']), DB::table('standalone_postgresqls')->update(['deleted_at' => '2026-01-01'])]],
        'deleted environment' => [fn () => [DB::table('applications')->update(['environment_id' => 0]), DB::table('standalone_postgresqls')->update(['environment_id' => 0])]],
    ]);

    it('follow the team', function (Closure $change) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($change) {
            $paths = ['/download/backup/'.dataDatabaseBackup(), '/download/volume-backup/'.dataVolumeBackup()];
            $browser->login('owner');
            $change();
            $browser->outside(DATA_STORED_FILE);
            foreach ($paths as $path) {
                dataDownload($browser, $path);
            }
        });
    })->with([
        'two-factor authentication' => [fn () => DB::table('teams')->where('id', dataTeam())->update(['is_two_factor_required' => true])],
        'key of another team' => [fn () => DB::table('private_keys')->update(['team_id' => 0])],
        'deleted server' => [fn () => DB::table('servers')->update(['deleted_at' => '2026-01-01'])],
        'volume without a resource' => [fn () => [DB::table('local_persistent_volumes')->update(['resource_id' => null, 'resource_type' => null])]],
    ]);

    it('come from the parts of a service and of a Compose application', function (string $owner) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($owner) {
            $part = DB::table('service_databases')->insertGetId(['uuid' => 'part-db', 'name' => 'db', 'image' => 'postgres', $owner.'_id' => dataId($owner), ...DATA_STAMPS]);
            $id = dataDatabaseBackup([], ['database_type' => ServiceDatabase::class, 'database_id' => $part]);
            $browser->login('owner');
            $browser->outside(DATA_STORED_FILE);
            dataDownload($browser, "/download/backup/$id");
            dataDownload($browser, '/download/volume-backup/'.dataVolumeBackup(type: $owner));
        });
    })->with(['service', 'application']);

    it('fall back to a copy in a storage', function (Closure $copies, bool $main) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($copies, $main) {
            $browser->random(['Location'], false);
            $storages = $copies();
            $id = dataDatabaseBackup(['local_storage_deleted' => true], $main ? ['s3_storage_id' => end($storages)] : [], $storages);
            $browser->login('owner');
            dataSigned($browser, $browser->get("/download/backup/$id"));
        });
    })->with([
        'two copies' => [fn (): array => [dataStorage('one'), dataStorage('two', ['use_path_style_endpoint' => false, 'region' => 'eu-1'])]],
        'unusable storage' => [fn (): array => [dataStorage('one', ['is_usable' => false])]],
        'storage of another team' => [fn (): array => [dataStorage('one', ['team_id' => 0])]],
    ])->with([true, false]);
});

describe('package lists of images', function () {
    it('are downloaded', function (string $user, string $type, string $format) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $format) {
            $browser->random(['serialNumber', 'documentNamespace', 'timestamp', 'created']);
            $server = DB::table('servers')->orderBy('id')->value('id');
            $sbom = fn (string $image, array $packages): int => DB::table('image_sboms')->insertGetId(['server_id' => $server, 'image_id' => $image, 'platform' => 'linux/amd64', 'packages' => json_encode($packages), 'last_used_at' => '2026-01-01']);
            $owner = $type === 'service' ? DB::table('service_databases')->insertGetId(['uuid' => 'part-db', 'name' => 'db', 'image' => 'postgres', 'service_id' => dataId('service'), ...DATA_STAMPS]) : dataId($type);
            $scan = fn (string $uuid, ?int $sbom, array $more = []): bool => DB::table('image_scans')->insert(['uuid' => $uuid, 'server_id' => $server, 'image_sbom_id' => $sbom, 'image_id' => "sha256:$uuid", 'image_ref' => 'ghcr.io/shop/Café:1.0', 'status' => 'completed', 'scanned_at' => '2026-01-01',
                'resource_type' => $type === 'service' ? ServiceDatabase::class : DATA_MODELS[$type][2], 'resource_id' => $owner, ...DATA_STAMPS, ...$more]);
            $scan('scan-new', $sbom('new', [
                ['id' => 'a1', 'name' => 'busybox', 'version' => '1.0', 'licenses' => ['MIT', 'MIT', 'GPL-2.0'], 'purl' => 'pkg:apk/alpine/busybox@1.0?a=<b>&c'],
                ['id' => 2, 'name' => "caf\u{e9} \u{1f600}/\"x\"", 'licenses' => ['See file', 'MIT']], 'text', [],
            ]), ['scanned_at' => '2026-02-01']);
            $scan('scan-old', $sbom('old', []));
            $browser->login($user);
            $download = fn (string $path) => dataDownload($browser, "$path?ui=svelte", ['Content-Disposition']);
            foreach (["scan-new/$format", 'scan-new/xml', "scan-old/$format", "scan-none/$format"] as $path) {
                $download(DATA_PATHS[$type]."/vulnerabilities/sbom/$path");
            }
            $download(str_replace(['env-production', 'env-staging'], ['env-staging', 'env-production'], DATA_PATHS[$type])."/vulnerabilities/sbom/scan-new/$format");
            DB::table('image_sboms')->update(['packages' => '[]']);
            $download(DATA_PATHS[$type]."/vulnerabilities/sbom/scan-new/$format");
        });
    })->with(['owner', 'member', 'granted', 'undecided'])->with(['application', 'service', 'database'])->with(['cyclonedx', 'spdx']);

    it('are those of the last finished deployment', function (string $status, int $preview) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($status, $preview) {
            $browser->random(['documentNamespace', 'created']);
            $server = DB::table('servers')->orderBy('id')->value('id');
            $sbom = DB::table('image_sboms')->insertGetId(['server_id' => $server, 'image_id' => 'x', 'platform' => 'linux/amd64', 'packages' => '[]', 'last_used_at' => '2026-01-01']);
            foreach ([['one', 'finished', 0], ['two', 'finished', 0], ['three', $status, $preview]] as [$name, $state, $pull]) {
                $deployment = DB::table('application_deployment_queues')->insertGetId(['application_id' => dataId('application'), 'deployment_uuid' => "deployment-$name", 'status' => $state, 'pull_request_id' => $pull, ...DATA_STAMPS]);
                foreach (['a', 'b'] as $image) {
                    DB::table('image_scans')->insert(['uuid' => "scan-$name-$image", 'server_id' => $server, 'image_sbom_id' => $sbom, 'image_id' => "$name-$image", 'image_ref' => $image, 'status' => 'completed', 'scanned_at' => '2026-01-01', 'deployment_queue_id' => $deployment, 'resource_type' => DATA_MODELS['application'][2], 'resource_id' => dataId('application'), ...DATA_STAMPS]);
                }
            }
            $browser->login('owner');
            foreach (['one-a', 'two-a', 'two-b', 'three-a'] as $scan) {
                dataDownload($browser, DATA_PATHS['application']."/vulnerabilities/sbom/scan-$scan/spdx?ui=svelte", ['Content-Disposition']);
            }
        });
    })->with(['finished', 'failed'])->with([0, 3]);
});
