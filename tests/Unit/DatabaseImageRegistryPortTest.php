<?php

use App\Models\ServiceDatabase;

it('detects a database image and its type', function (string $image, string $type) {
    expect(isDatabaseImage($image))->toBeTrue()
        ->and(ServiceDatabase::databaseTypeOfImage($image))->toBe($type);
})->with([
    'plain image with tag' => ['postgres:16', 'standalone-postgresql'],
    'plain image without tag' => ['mysql', 'standalone-mysql'],
    'registry with port' => ['registry.example:5000/team/postgres:16', 'standalone-postgresql'],
    'registry with port, no tag' => ['localhost:5000/mariadb', 'standalone-localhost:5000/mariadb'],
    'image digest' => ['mongo@sha256:'.str_repeat('a', 64), 'standalone-mongo'],
]);

it('does not detect an application image behind a registry with a port', function () {
    expect(isDatabaseImage('registry.example:5000/team/web:1.0'))->toBeFalse();
});
