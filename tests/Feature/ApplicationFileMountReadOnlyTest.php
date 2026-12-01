<?php

use App\Models\Application;
use App\Models\LocalFileVolume;

it('detects read-only application mounts whose source variable default contains a colon', function () {
    $application = new Application;
    $application->uuid = 'readonly-app';
    $application->docker_compose_raw = <<<'YAML'
services:
  web:
    image: nginx:alpine
    volumes:
      - ${CONFIG:-./config.yml}:/etc/config.yml:ro
      - ${DATA:-./data.yml}:/etc/data.yml
      - ./plain.conf:/etc/plain.conf:ro
YAML;

    $volume = fn (string $source, string $mountPath) => (new LocalFileVolume([
        'fs_path' => $application->workdir().'/'.$source,
        'mount_path' => $mountPath,
    ]))->setRelation('resource', $application);

    expect($volume('config.yml', '/etc/config.yml')->isReadOnlyVolume())->toBeTrue()
        ->and($volume('data.yml', '/etc/data.yml')->isReadOnlyVolume())->toBeFalse()
        ->and($volume('plain.conf', '/etc/plain.conf')->isReadOnlyVolume())->toBeTrue();
});
