<?php

use App\Jobs\RevalidateUnusableS3StoragesJob;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

$xml = ['Content-Type' => 'application/xml'];
$listing = ['match' => 'list-type=2', 'headers' => $xml, 'body' => '<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>bucket</Name><KeyCount>0</KeyCount><IsTruncated>false</IsTruncated></ListBucketResult>'];
$denied = ['match' => 'list-type=2', 'status' => 403, 'headers' => $xml, 'body' => '<?xml version="1.0"?><Error><Code>AccessDenied</Code><Message>Access Denied.</Message></Error>'];
$folder = ['match' => 'PROPFIND ', 'status' => 207, 'headers' => $xml, 'body' => '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/</d:href></d:response></d:multistatus>'];
$upload = [['match' => 'PUT ', 'status' => 201], ['match' => 'DELETE ', 'status' => 204]];
$mail = ['match' => 'api.resend.com', 'body' => ['id' => 'one']];
$cursor = RevalidateUnusableS3StoragesJob::CURSOR_CACHE_KEY;

/** The name of the uploaded test file and the headers of the AWS SDK are random. */
$normalize = function (array $result): array {
    foreach ($result['outside']['http'] as &$request) {
        if (isset($request['headers']['x-amz-date'])) {
            $request['headers'] = [];
        }
    }

    return json_decode(preg_replace('/\.coolify-write-test-[a-z0-9]{12}/', '.coolify-write-test', json_encode($result, JSON_THROW_ON_ERROR)), true);
};
$case = fn (array $more = []): array => $more + ['job' => RevalidateUnusableS3StoragesJob::class, 'outcome' => 'done', 'cache' => [$cursor], 'normalize' => $normalize, 'env' => ['RESEND_BASE_URL' => 'http://api.resend.com']];

return [
    // These jobs must change nothing.
    'idle' => [
        'does nothing without an unusable storage',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
        $team = Team::factory()->create(['id' => 0]);
        foreach (['owner', 'admin', 'member'] as $role) {
            User::factory()->create(['email' => "$role@example.com"])->teams()->attach($team, ['role' => $role]);
        }
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        $storage = fn (int $id, string $type, array $more = []) => S3Storage::forceCreate($more + ['id' => $id, 'uuid' => "storage-$id", 'name' => "Storage $id", 'type' => $type, 'team_id' => 0, 'region' => 'eu', 'bucket' => 'bucket', 'key' => 'key', 'secret' => 'secret',
            'endpoint' => ['s3' => "http://s3-$id.example.com", 'webdav' => 'http://dav.example.com', 'sftp' => 'sftp://files.example.com/x'][$type], 'is_usable' => false]);
        $storage(1, 's3');
        $storage(2, 's3', ['is_usable' => true]);
        $storage(3, 'webdav');
        $storage(4, 'sftp');
        $storage(5, 'sftp', ['private_key_id' => $key->id, 'secret' => '', 'sftp_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f']);
        $storage(6, 's3', ['unusable_email_sent' => true]);
    },

    'cases' => [
        'makes the storages usable that work again' => $case([
            'ssh' => [['match' => 'sftp ']], 'http' => [$listing, $folder, ...$upload],
            'check' => fn (array $result) => expect(json_encode($result['outside']['http']))->toContain('s3-1.example.com', 's3-6.example.com', 'dav.example.com')->not->toContain('s3-2.example.com')
                ->and($result['outside']['ssh'])->toHaveCount(1)
                ->and($result['cache'][$cursor][0])->toBeNull(),
        ]),
        'continues after the last tested storage' => $case([
            'before' => fn () => Cache::forever($cursor, 4),
            'ssh' => [['match' => 'sftp ']], 'http' => [$listing],
            'check' => fn (array $result) => expect($result['outside']['http'])->toHaveCount(1)->and($result['cache'][$cursor][0])->toBeNull(),
        ]),
        'tells the admins once about storages that still fail' => $case([
            'before' => function () {
                putenv('RESEND_BASE_URL=http://api.resend.com');
                InstanceSettings::find(0)->update(['resend_enabled' => true, 'resend_api_key' => 're_1', 'resend_from_address' => 'coolify@example.com', 'resend_from_name' => 'Coolify']);
            },
            'ssh' => [['match' => 'sftp ', 'stderr' => "Permission denied (publickey).\r\n", 'exit_code' => 255]], 'http' => [$mail, $denied, ['match' => 'PROPFIND ', 'status' => 401]],
            'check' => fn (array $result) => expect(array_filter($result['outside']['http'], fn (array $request): bool => str_contains($request['url'], 'resend')))->toHaveCount(8),
        ]),
        'does not stop at a storage that it cannot decrypt' => $case([
            'before' => fn () => DB::table('s3_storages')->where('id', 1)->update(['secret' => 'broken']),
            'http' => [$listing],
            'check' => fn (array $result) => expect(json_encode($result['outside']['http']))->toContain('s3-6.example.com'),
        ]),
        'does nothing without an unusable storage' => $case([
            'before' => fn () => DB::table('s3_storages')->update(['is_usable' => true]),
            'check' => fn (array $result) => expect($result['rows'])->toBe([]),
        ]),
    ],
];
