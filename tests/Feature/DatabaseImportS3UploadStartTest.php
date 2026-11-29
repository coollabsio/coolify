<?php

use App\Models\InstanceSettings;
use App\Models\S3Storage;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Support\DatabaseImport\DatabaseImportS3Upload;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Once;

uses(RefreshDatabase::class);

test('a storage that Coolify cannot connect to leaves no open upload behind', function () {
    Storage::fake();
    Once::flush();
    Team::factory()->create(['id' => 0]);
    $storage = S3Storage::create([
        'name' => 'Private endpoint',
        'region' => 'us-east-1',
        'key' => 'key',
        'secret' => 'secret',
        'bucket' => 'uploads',
        'endpoint' => 'http://10.0.0.5:9000',
        'is_usable' => true,
        'team_id' => 0,
    ]);
    InstanceSettings::forceCreate(['id' => 0, 'upload_s3_storage_id' => $storage->id]);
    $database = new StandalonePostgresql(['uuid' => 'db-uuid']);

    expect(fn () => DatabaseImportS3Upload::start($database, 7, 'backup.sql', 100))->toThrow(RuntimeException::class);

    expect(Storage::files(DatabaseImportS3Upload::MARKER_DIRECTORY.'/7'))->toBe([]);
});
