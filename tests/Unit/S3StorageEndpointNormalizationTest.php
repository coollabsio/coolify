<?php

use App\Actions\Storage\CreateS3Storage;
use App\Models\InstanceSettings;
use App\Models\S3Storage;
use App\Models\Team;
use Illuminate\Filesystem\FilesystemAdapter;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Storage;
use Illuminate\Validation\ValidationException;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

beforeEach(function () {
    if (! defined('CURLOPT_RESOLVE')) {
        define('CURLOPT_RESOLVE', 10203);
    }
    InstanceSettings::forceCreate(['id' => 0]);
    $this->team = Team::factory()->create();

    $disk = Mockery::mock(FilesystemAdapter::class);
    $disk->allows('files')->andReturn([]);
    Storage::shouldReceive('build')->andReturn($disk);
});

function createS3StorageWithEndpoint(string $endpoint, int $teamId): S3Storage
{
    return CreateS3Storage::run([
        'type' => 's3',
        'name' => 'Backups',
        'region' => 'us-east-1',
        'key' => 'access-key',
        'secret' => 'secret-key',
        'bucket' => 'backups',
        'endpoint' => $endpoint,
    ], $teamId);
}

it('normalizes the endpoint of a new S3 storage on the backend', function (string $endpoint, string $expected) {
    createS3StorageWithEndpoint($endpoint, $this->team->id);

    expect(S3Storage::query()->where('team_id', $this->team->id)->sole()->endpoint)->toBe($expected);
})->with([
    'missing scheme' => ['s3.example.com', 'https://s3.example.com'],
    'existing HTTP scheme' => ['http://s3.example.com:9000', 'http://s3.example.com:9000'],
    'hostname with port' => ['minio.example.com:9000', 'https://minio.example.com:9000'],
    'surrounding whitespace' => ['  s3.example.com  ', 'https://s3.example.com'],
    'DigitalOcean bucket endpoint' => ['https://bucket.nyc3.digitaloceanspaces.com', 'https://nyc3.digitaloceanspaces.com'],
]);

it('rejects an endpoint with a scheme that it does not rewrite to HTTPS', function (string $endpoint) {
    expect(fn () => createS3StorageWithEndpoint($endpoint, $this->team->id))
        ->toThrow(ValidationException::class);

    expect(S3Storage::query()->count())->toBe(0);
})->with([
    'malformed HTTP scheme' => ['http:/s3.example.com:9000'],
    'unsupported scheme' => ['ftp://s3.example.com'],
]);
