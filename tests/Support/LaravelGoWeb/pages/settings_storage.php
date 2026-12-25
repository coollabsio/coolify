<?php

use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\StandalonePostgresql;
use Illuminate\Support\Facades\DB;
use phpseclib3\Crypt\EC;

const STORAGE_HOST_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f';

/** One storage of each type, one in the root team and one of another team. */
function storageRows(LaravelGoWebLab $lab): void
{
    $now = ['created_at' => '2026-01-02 03:04:05', 'updated_at' => '2026-01-02 03:04:05'];
    foreach (['storage-login' => ['Bakery', false], 'storage-git' => ['Bakery', true], 'storage-foreign-key' => ['Garage', false]] as $uuid => [$team, $git]) {
        static $keys = [];
        $key = $keys[$uuid] ??= EC::createKey('Ed25519')->toString('OpenSSH');
        DB::table('private_keys')->insert([...$now, 'uuid' => $uuid, 'name' => "Key <$uuid>", 'private_key' => $lab->encrypter()->encryptString($key), 'fingerprint' => PrivateKey::generateFingerprint($key), 'is_git_related' => $git, 'team_id' => webTeam($team)]);
    }
    $row = fn (string $uuid, string $type, array $more = [], string $team = 'Bakery') => DB::table('s3_storages')->insert([...$now, 'uuid' => $uuid, 'name' => "Name <$uuid> long enough", 'type' => $type, 'region' => 'eu-1',
        'bucket' => $type === 's3' ? 'bucket' : null, 'key' => $lab->encrypter()->encryptString('login'), 'secret' => $lab->encrypter()->encryptString('store-secret'), 'is_usable' => true, 'team_id' => webTeam($team),
        'endpoint' => ['s3' => 'http://s3.example.com', 'sftp' => 'sftp://files.example.com:2222/backups/a%20b', 'ftps' => 'ftps://files.example.com', 'webdav' => 'http://dav.example.com/files/a%20b/?x=1#y'][$type], ...$more]);
    $row('store-s3', 's3', ['description' => 'About & more']);
    $row('store-virtual', 's3', ['endpoint' => 'https://oss-eu.aliyuncs.com', 'use_path_style_endpoint' => true, 'is_usable' => false, 'name' => 'Short']);
    $row('store-sftp', 'sftp', ['sftp_host_key' => STORAGE_HOST_KEY]);
    $row('store-key', 'sftp', ['private_key_id' => DB::table('private_keys')->where('uuid', 'storage-login')->value('id'), 'secret' => $lab->encrypter()->encryptString(''), 'endpoint' => 'sftp://[2001:db8::1]/']);
    $row('store-ftps', 'ftps');
    $row('store-webdav', 'webdav');
    $row('store-foreign', 's3', team: 'Garage');
}

/** Schedules of a database, a service, an application, a deleted database, and volumes. */
function storageSchedules(): void
{
    $ids = DB::table('s3_storages')->pluck('id', 'uuid');
    $database = StandalonePostgresql::where('uuid', 'postgres-shop')->first();
    $environment = $database->environment_id;
    $server = DB::table('servers')->where('team_id', webTeam())->orderBy('id')->value('id');
    $service = Service::withoutEvents(fn () => Service::forceCreate(['uuid' => 'storage-service', 'name' => 'Blog', 'environment_id' => $environment, 'server_id' => $server, 'destination_id' => $database->destination_id, 'destination_type' => $database->destination_type, 'docker_compose_raw' => '']));
    $part = fn (string $uuid, array $owner) => ServiceDatabase::withoutEvents(fn () => ServiceDatabase::forceCreate(['uuid' => $uuid, 'name' => "db $uuid", 'human_name' => 'Datenbank', 'image' => 'postgres:17', ...$owner]));
    $application = Application::query()->orderBy('id')->first();
    $parts = [$part('part-service', ['service_id' => $service->id]), $part('part-application', ['application_id' => $application->id])];

    $volume = fn (string $uuid, object $owner) => LocalPersistentVolume::withoutEvents(fn () => LocalPersistentVolume::forceCreate(['uuid' => $uuid, 'name' => "Volume $uuid", 'mount_path' => "/$uuid", 'resource_id' => $owner->id, 'resource_type' => $owner->getMorphClass()]));
    $directory = LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate(['uuid' => 'storage-directory', 'fs_path' => './Data', 'mount_path' => '/data', 'is_directory' => true, 'resource_id' => $parts[0]->id, 'resource_type' => $parts[0]->getMorphClass()]));

    $create = function (string $class, string $uuid, array $target, array $storages, array $more = []) use ($ids): void {
        $backup = $class::withoutEvents(fn () => $class::forceCreate(['uuid' => $uuid, 'team_id' => webTeam(), 'frequency' => 'Daily', 'enabled' => true, 'save_s3' => true, 's3_storage_id' => $ids[$storages[0]], ...$target, ...$more]));
        $backup->s3Storages()->sync(array_map(fn (string $uuid): int => $ids[$uuid], $more === ['timeout' => 100] ? [] : $storages));
    };
    $of = fn (object $record, string $name = 'database'): array => ["{$name}_id" => $record->id, "{$name}_type" => $record->getMorphClass()];
    $create(ScheduledDatabaseBackup::class, 'schedule-one', $of($database), ['store-s3']);
    $create(ScheduledDatabaseBackup::class, 'schedule-service', $of($parts[0]), ['store-webdav', 'store-s3']);
    $create(ScheduledDatabaseBackup::class, 'schedule-application', $of($parts[1]), ['store-s3', 'store-webdav', 'store-ftps']);
    $create(ScheduledDatabaseBackup::class, 'schedule-gone', ['database_id' => 999, 'database_type' => $database->getMorphClass()], ['store-s3']);
    $create(ScheduledDatabaseBackup::class, 'schedule-two', $of($database), ['store-s3', 'store-sftp'], ['enabled' => false, 'frequency' => '0 0 * * *']);
    $create(ScheduledDatabaseBackup::class, 'schedule-column', $of($database), ['store-s3'], ['timeout' => 100]);
    $create(ScheduledDatabaseBackup::class, 'schedule-off', $of($database), ['store-s3'], ['save_s3' => false]);
    $create(ScheduledDatabaseBackup::class, 'schedule-other', $of($database), ['store-webdav']);
    $create(ScheduledVolumeBackup::class, 'volume-directory', $of($directory, 'backupable'), ['store-s3']);
    $create(ScheduledVolumeBackup::class, 'volume-application', $of($volume('storage-volume', $application), 'backupable'), ['store-webdav', 'store-s3']);
    $create(ScheduledVolumeBackup::class, 'volume-database', $of($volume('storage-database', $database), 'backupable'), ['store-s3', 'store-webdav']);
    $create(ScheduledVolumeBackup::class, 'volume-gone', ['backupable_id' => 999, 'backupable_type' => LocalPersistentVolume::class], ['store-s3']);
    DB::unprepared('CLUSTER scheduled_database_backups USING scheduled_database_backups_pkey');
    DB::unprepared('CLUSTER scheduled_volume_backups USING scheduled_volume_backups_pkey');
}

function storageListing(int $status = 200, string $code = '', string $message = ''): array
{
    return ['match' => 'list-type=2', 'status' => $status, 'headers' => ['Content-Type' => 'application/xml'], 'body' => $code === ''
        ? '<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>bucket</Name><KeyCount>0</KeyCount><IsTruncated>false</IsTruncated></ListBucketResult>'
        : "<?xml version=\"1.0\"?><Error><Code>$code</Code><Message>$message</Message></Error>"];
}

/** @return list<array<string, mixed>> */
function storageWebdav(int $list = 207): array
{
    return [['match' => 'PROPFIND ', 'status' => $list, 'headers' => ['Content-Type' => 'application/xml'], 'body' => '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/files/a%20b/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>'],
        ['match' => 'PUT ', 'status' => 201], ['match' => 'DELETE ', 'status' => 204]];
}

function storageForm(array $form = []): array
{
    return [...['type' => 's3', 'name' => 'New storage (1) & co', 'description' => 'About', 'region' => ' eu-1 ', 'key' => ' AKID ', 'secret' => ' secret ', 'bucket' => 'bucket', 'endpointParts' => ['scheme' => 'http', 'host' => 's3.example.com', 'port' => '', 'path' => ''],
        'serverParts' => ['host' => '', 'port' => '', 'path' => ''], 'sftpAuth' => 'password', 'privateKeyId' => null, 'usePathStyleEndpoint' => true, 'skipTlsVerification' => false], ...$form];
}

function storageMail(): array
{
    DB::table('instance_settings')->update(['resend_enabled' => true, 'resend_api_key' => LaravelGoWebLab::get()->encrypter()->encryptString('re_1'), 'smtp_from_address' => 'coolify@example.com', 'smtp_from_name' => 'Coolify',
        'resend_from_address' => 'coolify@example.com', 'resend_from_name' => 'Coolify']);

    return ['match' => 'api.resend.com', 'body' => ['id' => 'one'], 'optional' => true];
}

describe('storage pages', function () {
    it('open for each kind of user', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $path) {
            storageRows($lab);
            storageSchedules();
            $user === 'guest' || $browser->login($user);
            $browser->visit($path);
            $user === 'granted' && $browser->refusedWithoutTeamList();
        });
    })->with(['owner', 'member', 'granted', 'root', 'guest'])->with(['/storages', '/storages/store-s3', '/storages/store-s3/resources', '/storages/store-s3/danger', '/storages/store-foreign', '/storages/none/danger']);

    it('show each type of storage', function (string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($path) {
            storageRows($lab);
            storageSchedules();
            DB::table('s3_storages')->where('uuid', 'store-ftps')->update(['endpoint' => '', 'is_usable' => false, 'name' => 'Ünïcödé 日本語日本語日本語']);
            $browser->login();
            $browser->visit($path);
        });
    })->with(['/storages/store-virtual', '/storages/store-sftp', '/storages/store-key', '/storages/store-ftps', '/storages/store-webdav', '/storages/store-webdav/resources', '/storages/store-sftp/resources', '/storages/store-virtual/danger']);

    it('load the private keys of the form later', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user) {
            storageRows($lab);
            $browser->login($user);
            $browser->visit('/storages', ['X-Inertia-Partial-Component' => 'Storage/Index', 'X-Inertia-Partial-Data' => 'privateKeys']);
        });
    })->with(['owner', 'member']);

    it('refuse the forms of other users', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $path) {
            storageRows($lab);
            storageSchedules();
            $user === 'guest' || $browser->login($user);
            $form = [...storageForm(), 'teamId' => webTeam(), 'kind' => 'database', 'backupId' => ScheduledDatabaseBackup::where('uuid', 'schedule-one')->value('id')];
            jsonForm($browser, "/storages$path", $form);
            inertiaForm($browser, "/storages$path", $form, page: '/storages');
            $path === '/store-s3' && jsonForm($browser, "/storages$path", method: 'DELETE');
            $user === 'granted' && $browser->refusedWithoutTeamList();
        });
    })->with(['member', 'granted', 'guest'])->with(['', '/store-s3', '/store-s3/test-connection', '/store-s3/reset-host-key', '/store-s3/backups/move', '/store-s3/backups/remove']);

    it('hide storages of other teams from forms', function (string $path, string $method = 'POST') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($path, $method) {
            storageRows($lab);
            $browser->login();
            jsonForm($browser, "/storages/store-foreign$path", storageForm(), $method);
        });
    })->with([[''], ['', 'DELETE'], ['/test-connection'], ['/reset-host-key'], ['/backups/move'], ['/backups/remove']]);
});

describe('storage forms', function () {
    it('create a storage', function (array $form, array $http = [], array $ssh = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($form, $http, $ssh) {
            storageRows($lab);
            foreach (['storage-login', 'storage-git', 'storage-foreign-key'] as $uuid) {
                if (($form['privateKeyId'] ?? null) === $uuid) {
                    $form['privateKeyId'] = DB::table('private_keys')->where('uuid', $uuid)->value('id');
                }
            }
            storageMail();
            $browser->random(['redirect']);
            $browser->login();
            $browser->outside(ssh: $ssh, http: $http);
            $form += ['teamId' => webTeam()];
            inertiaForm($browser, '/storages', storageForm($form), page: '/storages');
            jsonForm($browser, '/storages', storageForm($form));
        });
    })->with(function () {
        $sftp = ['type' => 'sftp', 'bucket' => null, 'serverParts' => ['host' => ' files.example.com ', 'port' => 2222, 'path' => '/backups/a b//']];
        $dav = ['type' => 'webdav', 'bucket' => null, 'endpointParts' => ['scheme' => 'http', 'host' => 'dav.example.com', 'port' => '', 'path' => 'files']];
        $reached = [['match' => 'sftp ', 'host_key' => STORAGE_HOST_KEY]];

        return [
            's3' => [[], [storageListing()]], 'virtual hosts' => [['usePathStyleEndpoint' => false, 'skipTlsVerification' => true], [storageListing()]],
            'rejected style' => [[], [['match' => 'http://s3.example.com/bucket'] + storageListing(403, 'SecondLevelDomainForbidden', 'Use virtual hosted style.'), storageListing()]],
            'denied' => [[], [storageListing(403, 'AccessDenied', 'Access <b>Denied</b>')]], 'nothing' => [array_fill_keys([...array_keys(storageForm()), 'teamId'], null)], 'nothing but the team' => [array_fill_keys(array_keys(storageForm()), null)], 'other team' => [['teamId' => 999]],
            'only a team' => [['type' => null, 'name' => '']], 'long' => [array_fill_keys(['name', 'description', 'region', 'key', 'secret', 'bucket'], str_repeat('x', 300))],
            'lists' => [['name' => ['x'], 'key' => ['x'], 'secret' => ['x'], 'endpointParts' => 'x', 'usePathStyleEndpoint' => 'maybe']], 'unknown type' => [['type' => 'smb']], 'name' => [['name' => 'New <storage>']], 'name of an unknown type' => [['name' => 'New <storage>', 'type' => 'smb']],
            'private address' => [['endpointParts' => ['scheme' => 'http', 'host' => '10.0.0.1', 'port' => '9000', 'path' => '']]], 'login in the address' => [['endpointParts' => ['scheme' => 'https', 'host' => 'a:b@s3.example.com', 'port' => '', 'path' => '/%0a']]],
            'bucket' => [['bucket' => 'a..b']],
            'webdav' => [$dav, storageWebdav()], 'webdav refused' => [$dav, storageWebdav(401)], 'webdav without a user' => [['key' => 'a"b'] + $dav],
            'sftp' => [$sftp, [], $reached], 'sftp with a key' => [['sftpAuth' => 'key', 'privateKeyId' => 'storage-login', 'secret' => null] + $sftp, [], $reached],
            'sftp with a Git key' => [['sftpAuth' => 'key', 'privateKeyId' => 'storage-git'] + $sftp], 'sftp with a foreign key' => [['sftpAuth' => 'key', 'privateKeyId' => 'storage-foreign-key'] + $sftp],
            'sftp without a key' => [['sftpAuth' => 'key'] + $sftp], 'sftp key text' => [['sftpAuth' => 'key', 'privateKeyId' => 'abc'] + $sftp], 'sftp without a method' => [['sftpAuth' => 'other', 'secret' => ''] + $sftp],
            'sftp refused' => [$sftp, [], [['match' => 'sftp ', 'stderr' => "ssh: connect to host 93.184.216.34 port 2222: Connection refused\r\n", 'exit_code' => 255]]],
            'ftps address' => [['type' => 'ftps', 'serverParts' => ['host' => '::1', 'port' => '', 'path' => 'x']]], 'ftps without a host' => [['type' => 'ftps']],
        ];
    });

    it('change a storage or test it', function (string $action, string $storage, array $form, array $http = [], array $ssh = [], array $row = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($action, $storage, $form, $http, $ssh, $row) {
            storageRows($lab);
            $row === [] || DB::table('s3_storages')->where('uuid', $storage)->update($row);
            if (($form['privateKeyId'] ?? null) === 'storage-login') {
                $form['privateKeyId'] = DB::table('private_keys')->where('uuid', 'storage-login')->value('id');
            }
            $mail = storageMail();
            $browser->login();
            $browser->outside(ssh: $ssh, http: [$mail, ...$http]);
            jsonForm($browser, "/storages/$storage$action", $form);
            $browser->visit("/storages/$storage");
        });
    })->with(['', '/test-connection'])->with(function () {
        $s3 = [...storageForm(), 'endpointParts' => null, 'secret' => ''];
        $server = fn (array $parts = []): array => [...$s3, 'serverParts' => [...['host' => 'files.example.com', 'port' => '2222', 'path' => 'backups/a b'], ...$parts]];
        $reached = [['match' => 'sftp ', 'host_key' => STORAGE_HOST_KEY]];

        return [
            's3' => ['store-s3', $s3, [storageListing()]], 'nothing changed' => ['store-s3', ['name' => 'Name <store-s3> long enough', 'description' => 'About & more', 'region' => 'eu-1', 'key' => 'login', 'secret' => '', 'bucket' => 'bucket', 'usePathStyleEndpoint' => true, 'skipTlsVerification' => false, 'sftpAuth' => 'password'], [storageListing()]],
            'new address' => ['store-s3', [...$s3, 'endpointParts' => ['scheme' => 'http', 'host' => 'other.example.com', 'port' => 9000, 'path' => ''], 'secret' => ' new '], [storageListing()], [], ['is_usable' => false, 'unusable_email_sent' => true]],
            'rejected style' => ['store-s3', $s3, [['match' => 'http://s3.example.com/bucket'] + storageListing(403, 'SecondLevelDomainForbidden', 'Use virtual hosted style.'), storageListing()]],
            'denied' => ['store-s3', $s3, [storageListing(403, 'AccessDenied', 'Access <b>Denied</b>')], [], ['unusable_email_sent' => false]], 'denied again' => ['store-s3', $s3, [storageListing(403, 'AccessDenied', 'Access <b>Denied</b>')], [], ['unusable_email_sent' => true]],
            'private address' => ['store-s3', [...$s3, 'endpointParts' => ['scheme' => 'http', 'host' => '10.0.0.1', 'port' => '', 'path' => '']]], 'empty' => ['store-s3', [], [storageListing()]],
            'saved login' => ['store-s3', $s3, [storageListing()], [], ['endpoint' => 'http://user:pass@s3.example.com']], 'lists' => ['store-s3', ['name' => ['x'], 'key' => ['x'], 'endpointParts' => [], 'usePathStyleEndpoint' => 'maybe']],
            'webdav' => ['store-webdav', $s3, storageWebdav()], 'webdav refused' => ['store-webdav', $s3, storageWebdav(500)], 'webdav name' => ['store-webdav', [...$s3, 'key' => "a\nb"], storageWebdav()],
            'sftp' => ['store-sftp', $server(), [], $reached], 'sftp on another port' => ['store-sftp', $server(['port' => '22']), [], $reached], 'sftp with a new key' => ['store-sftp', $server(), [], [['match' => 'sftp ', 'host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIB8eHRwbGhkYFxYVFBMSERAPDg0MCwoJCAcGBQQDAgEA']]],
            'sftp with a login key' => ['store-sftp', [...$server(), 'sftpAuth' => 'key', 'privateKeyId' => 'storage-login'], [], $reached], 'sftp without a login key' => ['store-sftp', [...$server(), 'sftpAuth' => 'key'], [], $reached],
            'sftp back to a password' => ['store-key', [...$server(), 'secret' => 'word'], [], $reached], 'sftp without a password' => ['store-key', $server(), [], $reached],
            'sftp without a saved host key' => ['store-sftp', $server(), [], $reached, ['sftp_host_key' => null]], 'ftps without a host' => ['store-ftps', $server(['host' => ''])],
        ];
    });

    it('reset the host key', function (string $storage) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($storage) {
            storageRows($lab);
            $browser->login();
            jsonForm($browser, "/storages/$storage/reset-host-key");
        });
    })->with(['store-sftp', 'store-virtual']);

    it('delete a storage', function (string $storage) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($storage) {
            storageRows($lab);
            storageSchedules();
            $browser->login();
            jsonForm($browser, "/storages/$storage", method: 'DELETE');
            $browser->visit('/storages');
        });
    })->with(['store-s3', 'store-webdav', 'store-key']);
});

describe('storage schedules', function () {
    it('move to another storage or stop', function (string $action, string $schedule, string $storage = 'store-s3', ?string $new = 'store-virtual') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($action, $schedule, $storage, $new) {
            storageRows($lab);
            storageSchedules();
            $kind = str_starts_with($schedule, 'volume') ? 'volume' : 'database';
            $browser->login();
            jsonForm($browser, "/storages/$storage/backups/$action", ['kind' => $kind, 'backupId' => DB::table("scheduled_{$kind}_backups")->where('uuid', $schedule)->value('id'),
                'newStorageId' => $new === null ? null : DB::table('s3_storages')->where('uuid', $new)->value('id')]);
            $browser->visit("/storages/$storage/resources");
        });
    })->with(function () {
        foreach (['move', 'remove'] as $action) {
            foreach (['schedule-one', 'schedule-service', 'schedule-application', 'schedule-gone', 'schedule-column', 'schedule-off', 'schedule-other', 'volume-directory', 'volume-application', 'volume-database', 'volume-gone'] as $schedule) {
                yield "$action $schedule" => [$action, $schedule];
            }
        }
        yield 'move to a storage of the schedule' => ['move', 'schedule-application', 'store-s3', 'store-webdav'];
        yield 'move to itself' => ['move', 'schedule-one', 'store-s3', 'store-s3'];
        yield 'move to nothing' => ['move', 'schedule-one', 'store-s3', null];
        yield 'move to a foreign storage' => ['move', 'schedule-one', 'store-s3', 'store-foreign'];
        yield 'move the second storage' => ['move', 'schedule-application', 'store-webdav'];
        yield 'remove the second storage' => ['remove', 'schedule-service'];
    });

    it('check the form', function (string $action, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($action, $form) {
            storageRows($lab);
            storageSchedules();
            $browser->login();
            jsonForm($browser, "/storages/store-s3/backups/$action", $form);
        });
    })->with(['move', 'remove'])->with([[[]], [['kind' => 'other', 'backupId' => 'x', 'newStorageId' => 'y']], [['kind' => 'database', 'backupId' => 0]], [['kind' => ['volume'], 'backupId' => [1]]]]);
});
