<?php

use App\Models\Application;
use App\Models\LocalFileVolume;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

it('detects read-only application mounts whose source variable default contains a colon', function () {
    $compose = <<<'YAML'
services:
  web:
    image: nginx:alpine
    volumes:
      - ${CONFIG:-./config.yml}:/etc/config.yml:ro
      - ${DATA:-./data.yml}:/etc/data.yml
      - ./plain.conf:/etc/plain.conf:ro
YAML;
    $application = Application::factory()->create(['uuid' => 'readonly-app', 'docker_compose_raw' => $compose]);

    $volume = fn (string $source, string $mountPath) => (new LocalFileVolume([
        'fs_path' => $application->workdir().'/'.$source,
        'mount_path' => $mountPath,
        'resource_type' => $application->getMorphClass(),
        'resource_id' => $application->id,
    ]));

    expect($volume('config.yml', '/etc/config.yml')->isReadOnlyVolume())->toBeTrue()
        ->and($volume('data.yml', '/etc/data.yml')->isReadOnlyVolume())->toBeFalse()
        ->and($volume('plain.conf', '/etc/plain.conf')->isReadOnlyVolume())->toBeTrue();
});
