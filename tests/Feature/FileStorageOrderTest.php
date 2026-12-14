<?php

use App\Models\Application;
use App\Models\LocalFileVolume;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

/**
 * PostgreSQL returns rows without ORDER BY in heap order, and an UPDATE writes the row to a new place.
 * SQLite returns them by id, so only the PostgreSQL run can fail here.
 */
test('file mounts keep their creation order after the first one is moved to another host path', function () {
    $application = Application::factory()->create();
    $mount = function (string $name) use ($application): LocalFileVolume {
        $fileStorage = $application->fileStorages()->make([
            'fs_path' => "/data/order-test/{$name}",
            'mount_path' => "/etc/certs/{$name}",
            'content' => $name,
        ])->forceFill(['uuid' => "order-test-{$name}"]);
        $fileStorage->saveQuietly();

        return $fileStorage;
    };
    $certificate = $mount('server.crt');
    $mount('server.key');

    $certificate->updateQuietly(['fs_path' => '/data/order-test/moved/server.crt']);

    expect($application->fileStorages()->pluck('mount_path')->all())
        ->toBe(['/etc/certs/server.crt', '/etc/certs/server.key'])
        ->and($application->load('fileStorages')->fileStorages->pluck('mount_path')->all())
        ->toBe(['/etc/certs/server.crt', '/etc/certs/server.key']);
});

test('volumes keep their creation order after the first one is renamed', function () {
    $application = Application::factory()->create();
    $first = $application->persistentStorages()->create(['name' => 'order-test-data', 'mount_path' => '/data']);
    $application->persistentStorages()->create(['name' => 'order-test-cache', 'mount_path' => '/cache']);

    $first->update(['name' => 'order-test-data-renamed']);

    expect($application->persistentStorages()->pluck('name')->all())
        ->toBe(['order-test-data-renamed', 'order-test-cache'])
        ->and($application->load('persistentStorages')->persistentStorages->pluck('name')->all())
        ->toBe(['order-test-data-renamed', 'order-test-cache']);
});
