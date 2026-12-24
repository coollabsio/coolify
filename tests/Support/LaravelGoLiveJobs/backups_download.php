<?php

use App\Jobs\PrepareFileDownloadJob;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/*
 * Uploads a download of the file browser from the server to S3. LaravelGo's unit tests compare the signature of the URLs.
 */
$link = 'file-browser-s3-download:download-1';
$slots = array_map(fn (int $slot): string => "file-download-pending:7:$slot", [1, 2, 3]);
/** The object key is random, and the AWS SDK signs with the real time. */
$normalize = function (array $result): array {
    $text = json_encode($result, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES);

    return json_decode(preg_replace(['~coolify-file-downloads/[A-Za-z0-9]{48}~', '~(X-Amz-(?:Credential=AKID%2F|Date=|Expires=|Signature=))[A-Za-z0-9-]+~'], ['coolify-file-downloads/<key>', '$1<time>'], $text), true);
};
$case = fn (array $args = [], array $more = []): array => $more + ['job' => PrepareFileDownloadJob::class, 'outcome' => 'done', 'cache' => [$link], 'normalize' => $normalize,
    'args' => $args + ['downloadId' => 'download-1', 'userId' => 7, 'serverId' => 1, 'container' => 'web-1', 'path' => "/data/it's ü.txt", 'isDir' => false, 'downloadName' => "it's ü \"x\".txt", 's3StorageId' => 1, 'useHelper' => false]];
$slotsAre = fn (array $owners) => expect(array_map(fn (string $slot): mixed => Cache::store('redis')->lockConnection()->get(Cache::getPrefix().$slot), $slots))->toBe($owners);
$ready = fn (string $command): Closure => fn (array $result) => expect($result['cache'][$link][0])->toMatchArray(['user_id' => 7, 'status' => 'ready'])
    ->and($result['cache'][$link][0]['url'])->toContain('https://s3.example.com/bucket/coolify-file-downloads/')
    ->and($result['queued'])->toHaveCount(1)
    ->and(json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES))->toContain($command, 'Content-Disposition');
$failed = fn (int $queued, int $commands): Closure => fn (array $result) => expect($result['cache'][$link][0]['status'])->toBe('failed')->and($result['queued'])->toHaveCount($queued)->and(array_filter($result['outside']['ssh'], fn (array $call): bool => $call['kind'] === 'batch'))->toHaveCount($commands);
$status = "Name:\tapp\nUid:\t1000\t1001\t1000\t1000\nGid:\t1000\t1002\t1000\t1000\nGroups:\t1002 33\nCapPrm:\t00000000000000c0\n";

return [
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
        Team::factory()->create(['id' => 0]);
        Team::factory()->create(['id' => 1]);
        $key = PrivateKey::factory()->create(['team_id' => 1]);
        foreach ([1 => 'root', 2 => 'deployer'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 1, 'private_key_id' => $key->id, 'ip' => "10.0.0.$id", 'user' => $user])->settings->update(['is_reachable' => true, 'is_usable' => true]);
        }
        foreach ([1 => [], 2 => ['team_id' => 1], 3 => ['is_usable' => false], 4 => ['type' => 'webdav', 'endpoint' => 'http://dav.example.com'], 5 => ['endpoint' => 'http://127.0.0.1:9000'], 6 => ['use_path_style_endpoint' => false]] as $id => $more) {
            S3Storage::forceCreate($more + ['id' => $id, 'uuid' => "storage-$id", 'name' => "Storage $id", 'type' => 's3', 'team_id' => 0, 'region' => 'eu', 'bucket' => 'bucket', 'key' => 'AKID', 'secret' => 'secret', 'endpoint' => 'https://s3.example.com', 'is_usable' => true]);
        }
    },

    'cases' => [
        'uploads a file of a container' => $case(more: [
            'before' => function () use ($slots) {
                Cache::lock($slots[0], 7400, 'other')->get();
                Cache::lock($slots[1], 7400, 'download-1')->get();
            },
            'normalize' => function (array $result) use ($normalize, $slotsAre) {
                $slotsAre(['other', null, null]);

                return $normalize($result);
            },
            'check' => $ready('docker exec'),
        ]),
        'uploads a folder without root' => $case(['serverId' => 2, 'isDir' => true, 'path' => '/data', 'downloadName' => 'data.tar.gz'], ['check' => $ready('sudo')]),
        'uploads with the helper' => $case(['useHelper' => true], ['ssh' => [['match' => 'docker inspect', 'stdout' => $status]], 'check' => $ready('--user')]),
        'uploads a file of the host' => $case(['container' => null, 'path' => '/data/coolify/backups/a b.dmp', 'downloadName' => ''], ['check' => $ready('curl -fsS')]),
        'uploads a file of the host without root' => $case(['container' => null, 'path' => '/data/coolify/backups/a.dmp', 'serverId' => 2, 'downloadName' => '0'], ['check' => $ready('sudo')]),
        'uses the host name of the bucket' => $case(['s3StorageId' => 6], ['check' => fn (array $result) => expect($result['cache'][$link][0]['url'])->toContain('https://bucket.s3.example.com/')]),
        'fails when the upload fails' => $case(more: ['ssh' => [['match' => 'curl', 'exit_code' => 22, 'stderr' => 'curl: (22) https://s3.example.com']], 'check' => $failed(1, 1)]),
        'fails without a process of the container' => $case(['useHelper' => true], ['check' => $failed(1, 1)]),
        'refuses an unsafe path' => $case(['path' => '/data/$(id)'], ['check' => $failed(1, 0)]),
        'refuses an unsafe path on the host' => $case(['path' => '/data;id', 'container' => null], ['check' => $failed(1, 0)]),
        'refuses a storage of another team' => $case(['s3StorageId' => 2], ['check' => $failed(0, 0)]),
        'refuses an unusable storage' => $case(['s3StorageId' => 3], ['check' => $failed(0, 0)]),
        'refuses a storage that is not S3' => $case(['s3StorageId' => 4], ['check' => $failed(0, 0)]),
        'refuses an internal endpoint' => $case(['s3StorageId' => 5], ['check' => $failed(1, 0)]),
        'fails without the keys of the storage' => $case(more: ['before' => fn () => DB::table('s3_storages')->where('id', 1)->update(['secret' => 'broken']), 'check' => $failed(1, 0)]),
        'fails without the server' => $case(['serverId' => 99], ['check' => $failed(0, 0)]),
    ],
];
