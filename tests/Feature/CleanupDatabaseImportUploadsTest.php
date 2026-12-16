<?php

use App\Actions\Database\StartDatabaseImport;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Storage;

beforeEach(function () {
    Storage::fake('local');
    Cache::flush();
});

function stageDatabaseImportUploadForCleanupTest(string $databaseUuid, string $uploadId, Carbon $modifiedAt): string
{
    $directory = "upload/imports/1/{$databaseUuid}/{$uploadId}";
    Storage::put("{$directory}/restore", 'dump');
    touch(Storage::path("{$directory}/restore"), $modifiedAt->getTimestamp());

    return $directory;
}

it('deletes staged API import uploads older than a day and keeps newer ones', function () {
    $old = stageDatabaseImportUploadForCleanupTest('db-old', 'f4c1d3a2-0000-4000-8000-000000000001', now()->subHours(25));
    $fresh = stageDatabaseImportUploadForCleanupTest('db-fresh', 'f4c1d3a2-0000-4000-8000-000000000002', now()->subHours(23));

    $this->artisan('cleanup:database-import-uploads')->assertSuccessful();

    expect(Storage::exists($old))->toBeFalse()
        ->and(Storage::exists('upload/imports/1/db-old'))->toBeFalse()
        ->and(Storage::exists("{$fresh}/restore"))->toBeTrue();
});

it('keeps an old staged upload while an import of its database holds the import lock', function () {
    $directory = stageDatabaseImportUploadForCleanupTest('db-busy', 'f4c1d3a2-0000-4000-8000-000000000003', now()->subDays(2));
    $lock = Cache::lock(StartDatabaseImport::lockKey('db-busy'), 60);
    $lock->get();

    $this->artisan('cleanup:database-import-uploads')->assertSuccessful();

    expect(Storage::exists("{$directory}/restore"))->toBeTrue();

    $lock->release();
    $this->artisan('cleanup:database-import-uploads')->assertSuccessful();

    expect(Storage::exists($directory))->toBeFalse();
});

it('deletes staged UI import uploads older than a day unless an import holds the lock', function () {
    foreach (['db-ui-old' => 25, 'db-ui-fresh' => 23, 'db-ui-busy' => 48] as $uuid => $hours) {
        Storage::put("upload/7/{$uuid}/restore", 'dump');
        touch(Storage::path("upload/7/{$uuid}/restore"), now()->subHours($hours)->getTimestamp());
    }
    $lock = Cache::lock(StartDatabaseImport::lockKey('db-ui-busy'), 60);
    $lock->get();

    $this->artisan('cleanup:database-import-uploads')->assertSuccessful();

    expect(Storage::exists('upload/7/db-ui-old'))->toBeFalse()
        ->and(Storage::exists('upload/7/db-ui-fresh/restore'))->toBeTrue()
        ->and(Storage::exists('upload/7/db-ui-busy/restore'))->toBeTrue();
    $lock->release();
});

it('deletes old UI import uploads that were staged before the team was in the path', function () {
    Storage::put('upload/db-legacy/restore', 'dump');
    touch(Storage::path('upload/db-legacy/restore'), now()->subHours(25)->getTimestamp());

    $this->artisan('cleanup:database-import-uploads')->assertSuccessful();

    expect(Storage::exists('upload/db-legacy'))->toBeFalse();
});
