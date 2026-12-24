<?php

use App\Enums\BackupStorageType;
use App\Models\InstanceSettings;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoStubs\FtpsServer;

foreach (['account', 'data-environment', 'data-files', 'data-downloads', 'data-import'] as $page) {
    require_once __DIR__."/$page.php";
}

const GAPS_FILE = '/data/coolify/backups/shop/Kätzchen 1.dmp';
const GAPS_HOST_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f';

/** An SFTP, FTPS or WebDAV storage. The FTPS server runs on localhost. */
function gapsStorage(string $type, array $more = [], array $ftps = []): int
{
    $endpoint = ['sftp' => 'sftp://files.example.com:2222/backups/db', 'webdav' => 'http://dav.example.com/files/a%20b/', 'ftps' => ''][$type];
    if ($type === 'ftps') {
        InstanceSettings::find(0)->update(['webhook_allow_localhost' => true, 'webhook_allowed_internal_hosts' => ['localhost']]);
        $endpoint = 'ftps://localhost:'.FtpsServer::start($ftps + ['directories' => ['/backups', '/backups/data', '/backups/data/coolify', '/backups/data/coolify/backups', '/backups/data/coolify/backups/shop']], LaravelGoWebLab::get()->world->directory).'/backups';
    }

    return dataStorage("gaps-$type", ['type' => BackupStorageType::from($type)->value, 'endpoint' => $endpoint, 'bucket' => null, 'key' => Crypt::encryptString('login'), 'secret' => Crypt::encryptString('pass word'),
        'sftp_host_key' => $type === 'sftp' ? GAPS_HOST_KEY : null, ...$more]);
}

/** The PROPFIND answer for a file, or for a directory without a size. */
function gapsDav(?int $size): array
{
    return ['match' => 'PROPFIND ', 'status' => 207, 'headers' => ['Content-Type' => 'application/xml'],
        'body' => '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/x</d:href><d:propstat><d:prop>'.($size === null ? '<d:resourcetype><d:collection/></d:resourcetype>' : "<d:resourcetype/><d:getcontentlength>$size</d:getcontentlength>").'</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>'];
}

/** The file on the storage: rules of SFTP, FTPS and WebDAV. A check of the storage also writes and deletes a file with WebDAV. */
function gapsContent(string $type, string $path, string $content, array $sftp = []): array
{
    return ['ssh' => $type === 'sftp' ? [['match' => 'sftp ', 'contents' => ["/backups/db$path" => $content], ...$sftp]] : [],
        'http' => $type === 'webdav' ? [gapsDav(strlen($content)), ['match' => 'GET ', 'body' => $content, 'optional' => true], ['match' => 'PUT ', 'status' => 201, 'optional' => true], ['match' => 'DELETE ', 'status' => 204, 'optional' => true]] : [], 'ftps' => ['contents' => ["/backups$path" => $content]]];
}

describe('gaps of backup storages', function () {
    it('downloads a backup through Coolify', function (string $type, string $kind, string $content, array $sftp = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $kind, $content, $sftp) {
            $rules = gapsContent($type, GAPS_FILE, $content, $sftp);
            $storage = gapsStorage($type, ftps: $rules['ftps']);
            $gone = ['local_storage_deleted' => true, 'filename' => GAPS_FILE];
            if ($kind === 'backup') {
                $id = dataDatabaseBackup($gone, [], [$storage]);
            } else {
                $id = dataVolumeBackup($gone);
                DB::table('volume_backup_s3_replicas')->insert(['execution_id' => $id, 's3_storage_id' => $storage, 's3_uploaded' => true, 's3_storage_deleted' => false, ...DATA_STAMPS]);
            }
            accountLogin($browser, 'owner');
            $browser->outside($rules['ssh'], $rules['http']);
            $reply = dataDownload($browser, "/download/$kind/$id");
            expect($reply->status)->toBe(200)->and($reply->body === $content)->toBeTrue()->and($reply->header('Content-Length'))->toBe((string) strlen($content));
            $browser->send('HEAD', "/download/$kind/$id", null);
        });
    })->with(['sftp', 'ftps', 'webdav'])->with(['backup', 'volume-backup'])->with(['text' => ["a\0b"], 'empty' => ['']])
        ->with([[[]]]);

    it('downloads a long file through SFTP', function (int $size, array $sftp) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($size, $sftp) {
            $content = str_repeat("0123456789abcde\n", intdiv($size, 16));
            $id = dataDatabaseBackup(['local_storage_deleted' => true, 'filename' => GAPS_FILE], [], [gapsStorage('sftp')]);
            accountLogin($browser, 'owner');
            $browser->outside(gapsContent('sftp', GAPS_FILE, $content, $sftp)['ssh']);
            expect($browser->get("/download/backup/$id")->body === $content)->toBeTrue();
            for ($i = 0; $i < 100 && ! is_file("{$lab->world->directory}/ssh.jsonl"); $i++) {
                usleep(20_000); // The browser has the whole file before the runtime closes the connection.
            }
        });
    })->with([[1_600_000, []], [100_000, ['part' => 10_000]]]);

    it('takes the next copy when a storage has no file', function (Closure $copies, array $ssh, array $http, int $status) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($copies, $ssh, $http, $status) {
            $browser->random(['Location'], false);
            $id = dataDatabaseBackup(['local_storage_deleted' => true, 'filename' => GAPS_FILE], [], $copies());
            accountLogin($browser, 'owner');
            $browser->outside($ssh, $http)->onlyRefusals($status === 404);
            expect($browser->get("/download/backup/$id")->status)->toBe($status);
        });
    })->with([
        'no file on SFTP, then WebDAV' => [fn (): array => [gapsStorage('sftp'), gapsStorage('webdav')], [], [gapsDav(3), ['match' => 'GET ', 'body' => 'abc']], 200],
        'no answer, then S3' => [fn (): array => [gapsStorage('webdav'), dataStorage('one')], [], [['match' => 'PROPFIND ', 'status' => 500]], 302],
        'a directory' => [fn (): array => [gapsStorage('webdav')], [], [gapsDav(null)], 404],
        'login refused' => [fn (): array => [gapsStorage('sftp')], [['match' => 'sftp ', 'stderr' => 'Permission denied (password).', 'exit_code' => 255]], [], 404],
        'no saved host key' => [fn (): array => [gapsStorage('sftp', ['sftp_host_key' => null])], [], [], 404],
        'no directory on FTPS' => [fn (): array => [gapsStorage('ftps')], [], [], 404],
        'not usable' => [fn (): array => [gapsStorage('webdav', ['is_usable' => false])], [], [], 404],
        'another team' => [fn (): array => [gapsStorage('webdav', ['team_id' => 0])], [], [], 404],
    ]);

    it('checks a backup for an import', function (string $user, string $type, string $path, ?string $toast, array $rules = [], array $more = [], string $database = 'database/postgres-shop') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $path, $toast, $rules, $more, $database) {
            dataImports();
            $all = gapsContent($type, '/dumps/a.sql', str_repeat('x', 1536), ['directories' => ['/backups', '/backups/db']]);
            $id = gapsStorage($type, $more, $all['ftps'] + ['directories' => ['/backups', '/backups/dumps']]);
            accountLogin($browser, $user);
            $refused = ! str_starts_with($toast ?? '', 'Size');
            $optional = fn (array $rules): array => array_map(fn (array $rule): array => $rule + ['optional' => $refused], $rules);
            $browser->outside($optional($rules['ssh'] ?? $all['ssh']), $optional($rules['http'] ?? $all['http']))->onlyRefusals($toast === null);
            $reply = dataPost($browser, DATA_IMPORT."/$database/check-s3", ['storageId' => $id, 'path' => $path]);
            $toast === null ? expect($reply->status)->toBeIn([403, 404]) : expect($reply->body)->toContain($toast);
        });
    })->with([
        ['owner', 'sftp', 'dumps/a.sql', 'Size: 1.5 KB'], ['owner', 'ftps', '/dumps/a.sql', 'Size: 1.5 KB'], ['owner', 'webdav', 'dumps/a.sql', 'Size: 1.5 KB'],
        ['owner', 'sftp', 'dumps/b.sql', 'File not found'], ['owner', 'ftps', 'dumps/b.sql', 'File not found'], ['owner', 'sftp', 'a$b', 'Invalid file path'],
        ['member', 'sftp', 'dumps/a.sql', null], ['granted', 'sftp', 'dumps/a.sql', 'error'],
        'host key' => ['owner', 'sftp', 'dumps/a.sql', 'error', [], ['sftp_host_key' => null]],
        'another team' => ['owner', 'webdav', 'dumps/a.sql', null, [], ['team_id' => 0]],
        'refused' => ['owner', 'webdav', 'dumps/a.sql', 'error', ['http' => [['match' => 'PROPFIND ', 'status' => 403]]]],
        'lost' => ['owner', 'sftp', 'dumps/a.sql', 'error', ['ssh' => [['match' => 'sftp ', 'stderr' => 'Connection refused', 'exit_code' => 255]]]],
    ]);

    it('imports a backup', function (string $user, string $type, bool $starts = true) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $starts) {
            $browser->random(['operation_uuid', 'operationUuid']);
            dataImports();
            $all = gapsContent($type, '/dumps/a.sql', str_repeat('x', 4096), ['directories' => ['/backups', '/backups/db']]);
            $id = gapsStorage($type, ftps: $all['ftps'] + ['directories' => ['/backups', '/backups/dumps']]);
            accountLogin($browser, $user);
            $optional = fn (array $rules): array => array_map(fn (array $rule): array => $rule + ['optional' => true], $rules);
            $browser->outside($optional([...$all['ssh'], ...dataImportRules()]), $optional($all['http']))->onlyRefusals(in_array($user, ['member'], true));
            $reply = dataPost($browser, DATA_IMPORT.'/database/postgres-shop/run', ['source' => 's3', 'storageId' => $id, 'path' => 'dumps/a.sql', 'password' => LARAVEL_GO_WEB_PASSWORD]);
            expect(isset(json_decode($reply->body, true)['activityId']))->toBe($starts);
        });
    })->with([['owner', 'sftp'], ['owner', 'ftps'], ['owner', 'webdav'], ['member', 'sftp', false], ['granted', 'sftp', false]]);
});
