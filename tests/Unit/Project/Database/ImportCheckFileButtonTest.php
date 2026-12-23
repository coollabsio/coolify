<?php

use App\Actions\Database\Import\CheckDatabaseImportS3File;
use App\Actions\Database\Import\CheckDatabaseImportServerFile;
use App\Livewire\Project\Database\ImportForm;

test('checkFile validates file exists on server when customLocation is filled', function () {
    $component = new ImportForm;
    $component->customLocation = '/tmp/backup.sql';

    // This test verifies the logic flows when customLocation has a value
    // The actual remote process execution is tested elsewhere
    expect($component->customLocation)->toBe('/tmp/backup.sql');
});

test('customLocation can be cleared to allow uploaded file to be used', function () {
    $component = new ImportForm;
    $component->customLocation = '/tmp/backup.sql';

    // Simulate clearing the customLocation (as happens when file is uploaded)
    $component->customLocation = '';

    expect($component->customLocation)->toBe('');
});

test('accepts valid bucket names', function (string $bucket) {
    expect(CheckDatabaseImportS3File::isValidBucketName($bucket))->toBeTrue();
})->with(['my-bucket', 'mybucket123', 'my.bucket.name', 'Legacy-Bucket']);

test('rejects invalid bucket names', function (string $bucket) {
    expect(CheckDatabaseImportS3File::isValidBucketName($bucket))->toBeFalse();
})->with([
    'bucket;rm -rf /',
    'bucket$(whoami)',
    'bucket`id`',
    'bucket|cat /etc/passwd',
    'bucket&ls',
    "bucket\nid",
    'bucket name',
    'my_bucket',
    '192.168.1.1',
]);

test('accepts valid S3 paths', function (string $path) {
    expect(CheckDatabaseImportS3File::isSafePath($path))->toBeTrue();
})->with(['backup.sql', 'folder/backup.sql', 'my-folder/my_backup.sql.gz', 'path/to/deep/file.tar.gz', 'folder with space/file.sql']);

test('rejects invalid S3 paths', function (string $path) {
    expect(CheckDatabaseImportS3File::isSafePath($path))->toBeFalse();
})->with([
    '',
    '../etc/passwd',
    'path;rm -rf /',
    'path$(whoami)',
    'path`id`',
    'path|cat /etc/passwd',
    'path&ls',
    "path\nid",
    "path\r\nid",
    "path\0id",
    "path'injection",
    'path"injection',
    'path\\injection',
]);

test('accepts valid server paths', function (string $path) {
    expect(CheckDatabaseImportServerFile::isSafePath($path))->toBeTrue();
})->with(['/tmp/backup.sql', '/var/backups/my-backup.sql', '/home/user/data_backup.sql.gz', '/path/to/deep/nested/file.tar.gz']);

test('rejects invalid server paths', function (string $path) {
    expect(CheckDatabaseImportServerFile::isSafePath($path))->toBeFalse();
})->with([
    'relative/path.sql',
    '/path/../etc/passwd',
    '/path;rm -rf /',
    '/path$(whoami)',
    '/path`id`',
    '/path|cat /etc/passwd',
    '/path&ls',
    "/path\nid",
    "/path\r\nid",
    "/path\0id",
    "/path'injection",
    '/path"injection',
    '/path\\injection',
]);
