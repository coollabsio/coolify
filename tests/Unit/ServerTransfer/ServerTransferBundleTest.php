<?php

use App\Services\ServerTransfer\ServerTransferBundle;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Tests\TestCase;

uses(TestCase::class);

test('wrap adds schema version export id and timestamp', function () {
    $bundle = ServerTransferBundle::wrap(['server' => ['uuid' => 'abc']]);

    expect($bundle['schema_version'])->toBe(ServerTransferBundle::SCHEMA_VERSION)
        ->and($bundle['export_id'])->toBeString()->not->toBeEmpty()
        ->and($bundle['exported_at'])->toBeString()
        ->and($bundle['server']['uuid'])->toBe('abc');
});

test('validate rejects missing required fields', function () {
    $result = ServerTransferBundle::validate([]);

    expect($result['valid'])->toBeFalse()
        ->and($result['errors'])->not->toBeEmpty();
});

test('validate accepts a minimal valid bundle', function () {
    $bundle = ServerTransferBundle::wrap([
        'private_key' => ['private_key' => "-----BEGIN OPENSSH PRIVATE KEY-----\ntest\n-----END OPENSSH PRIVATE KEY-----"],
        'server' => [
            'uuid' => 'srv-1',
            'name' => 'web',
            'ip' => '10.0.0.1',
            'port' => 22,
            'user' => 'root',
        ],
        'destinations' => [],
        'projects' => [],
    ]);

    $result = ServerTransferBundle::validate($bundle);

    expect($result['valid'])->toBeTrue()
        ->and($result['warnings'])->not->toBeEmpty(); // empty destinations warning
});

test('assertValid throws validation exception', function () {
    ServerTransferBundle::assertValid(['schema_version' => 99]);
})->throws(ValidationException::class);

test('validate reads bundles of older instances and rejects unknown schema versions', function (int $version, bool $valid) {
    expect(ServerTransferBundle::validate([...bundleTestMinimalBundle(), 'schema_version' => $version])['valid'])->toBe($valid);
})->with([
    'before the first version' => [0, false],
    'without environment access of tokens' => [1, true],
    'with environment access of tokens' => [2, true],
    'from a newer instance' => [3, false],
]);

function bundleTestMinimalBundle(): array
{
    return ServerTransferBundle::wrap([
        'private_key' => ['private_key' => 'x'],
        'server' => ['uuid' => 's', 'name' => 'n', 'ip' => '1.1.1.1', 'port' => 22, 'user' => 'root'],
        'destinations' => [],
        'projects' => [],
    ]);
}

test('validate rejects a bundle from a newer or unknown Coolify version', function (?string $version, string $error) {
    $bundle = bundleTestMinimalBundle();
    $bundle['coolify_version'] = $version;

    $result = ServerTransferBundle::validate($bundle);

    expect($result['valid'])->toBeFalse()
        ->and(implode(' ', $result['errors']))->toContain($error);
})->with([
    'newer' => ['99.0.0', 'Upgrade this instance'],
    'missing' => [null, 'Missing coolify_version'],
]);

test('validate accepts a bundle from an older Coolify version', function () {
    $bundle = bundleTestMinimalBundle();
    $bundle['coolify_version'] = '4.0.0';

    expect(ServerTransferBundle::validate($bundle)['valid'])->toBeTrue();
});

test('validate accepts Coolify ids and legacy RFC 4122 uuids', function () {
    $bundle = bundleTestMinimalBundle();
    $bundle['server']['uuid'] = new_public_id();
    $bundle['private_key']['uuid'] = (string) Str::uuid();
    $bundle['volume_backups'] = [['uuid' => 'abc_DEF-123', 's3_storage_uuids' => [(string) Str::uuid()], 'frequency' => 'daily']];

    expect(ServerTransferBundle::validate($bundle)['errors'])->toBe([]);
});

test('validate rejects an unsafe id in an id list', function () {
    $bundle = bundleTestMinimalBundle();
    $bundle['volume_backups'] = [['s3_storage_uuids' => ['ok', '../../x']]];

    expect(ServerTransferBundle::validate($bundle)['errors'])->toContain('volume_backups.0.s3_storage_uuids.1 is not a valid id. An id may only contain letters, digits, hyphens, and underscores (at most 64 characters).');
});

function bundleTestWithDatabasePorts(array $attributes): array
{
    $bundle = bundleTestMinimalBundle();
    $bundle['projects'] = [['environments' => [['databases' => [['attributes' => $attributes]]]]]];

    return $bundle;
}

test('validate accepts the port values that older databases have', function (array $attributes) {
    expect(ServerTransferBundle::validate(bundleTestWithDatabasePorts($attributes))['errors'])->toBe([]);
})->with([
    'no ports' => [['ports_mappings' => null, 'public_port' => null]],
    'empty mappings' => [['ports_mappings' => '']],
    'mapping list' => [['ports_mappings' => '5432:5432,8080:80']],
    'spaces and a trailing comma' => [['ports_mappings' => '5432:5432, 8080:80,']],
    'container port only' => [['ports_mappings' => '5432']],
    'ip, range and protocol' => [['ports_mappings' => '127.0.0.1:8000-8010:8000-8010/udp,[::1]::80']],
    'public port below 1024' => [['public_port' => 543]],
    'public port as digit string' => [['public_port' => '5432']],
]);

test('validate rejects garbage database port values', function (array $attributes, string $field) {
    $errors = ServerTransferBundle::validate(bundleTestWithDatabasePorts($attributes))['errors'];

    expect(implode(' ', $errors))->toContain("projects.0.environments.0.databases.0.{$field}");
})->with([
    'shell in mappings' => [['ports_mappings' => '5432:5432; rm -rf /'], 'ports_mappings'],
    'yaml in mappings' => [['ports_mappings' => "5432:5432\nprivileged: true"], 'ports_mappings'],
    'letters in mappings' => [['ports_mappings' => 'abc:def'], 'ports_mappings'],
    'mappings as array' => [['ports_mappings' => ['5432:5432']], 'ports_mappings'],
    'public port zero' => [['public_port' => 0], 'public_port'],
    'public port too high' => [['public_port' => 70000], 'public_port'],
    'public port text' => [['public_port' => '5432; id'], 'public_port'],
]);

test('validate rejects compose domains that are not http or https URLs', function () {
    $bundle = bundleTestMinimalBundle();
    $bundle['projects'] = [['environments' => [['applications' => [[
        'attributes' => ['docker_compose_domains' => json_encode(['web' => ['domain' => 'ftp://app.example.com']])],
        'previews' => [['docker_compose_domains' => json_encode(['web' => ['domain' => 'https://pr-1.example.com,ftp://pr-1.example.com']])]],
    ]]]]]];

    $errors = ServerTransferBundle::validate($bundle)['errors'];

    expect($errors)->toHaveCount(2)
        ->and($errors[0])->toContain('applications.0.docker_compose_domains.web.domain')
        ->and($errors[1])->toContain('previews.0.docker_compose_domains.web.domain');
});

test('validate accepts valid compose domains', function () {
    $bundle = bundleTestMinimalBundle();
    $bundle['projects'] = [['environments' => [['applications' => [[
        'attributes' => ['docker_compose_domains' => json_encode(['web' => ['domain' => 'https://app.example.com'], 'db' => ['domain' => '']])],
    ]]]]]];

    expect(ServerTransferBundle::validate($bundle)['errors'])->toBe([]);
});

test('validate rejects certificate names that are not host names', function () {
    $bundle = bundleTestMinimalBundle();
    $bundle['ssl_certificates'] = [
        ['common_name' => 'a$b', 'subject_alternative_names' => ['DNS:control-name']],
        ['common_name' => 'database', 'subject_alternative_names' => ["DNS:abc\ndef"]],
        ['common_name' => 'database', 'subject_alternative_names' => 'DNS:abc'],
        ['common_name' => 'db production', 'is_ca_certificate' => false, 'subject_alternative_names' => []],
    ];

    $errors = ServerTransferBundle::validate($bundle)['errors'];

    expect($errors)->toHaveCount(4)
        ->and($errors[0])->toContain('ssl_certificates.0.common_name')
        ->and($errors[1])->toContain('ssl_certificates.1.subject_alternative_names.0')
        ->and($errors[2])->toContain('ssl_certificates.2.subject_alternative_names')
        ->and($errors[3])->toContain('ssl_certificates.3.common_name');
});

test('validate accepts the certificate names that Coolify exports', function () {
    $bundle = bundleTestMinimalBundle();
    $bundle['ssl_certificates'] = [
        ['common_name' => 'Coolify CA Certificate', 'is_ca_certificate' => true, 'subject_alternative_names' => null],
        ['common_name' => 'k8s0wsc8kg4w8ckks4ss0wcc', 'subject_alternative_names' => ['DNS:k8s0wsc8kg4w8ckks4ss0wcc', 'IP:10.0.0.5']],
        ['common_name' => null],
    ];

    expect(ServerTransferBundle::validate($bundle)['errors'])->toBe([]);
});

test('validate rejects backup storages with a local or private endpoint or an invalid bucket', function (array $storage, string $field) {
    $bundle = bundleTestMinimalBundle();
    $bundle['s3_storages'] = [$storage];

    $result = ServerTransferBundle::validate($bundle);

    expect($result['valid'])->toBeFalse()
        ->and(implode(' ', $result['errors']))->toContain('s3_storages.0: ')
        ->and(implode(' ', $result['errors']))->toContain($field);
})->with([
    'loopback S3' => [['endpoint' => 'http://127.0.0.1:9000', 'bucket' => 'backups'], 'endpoint'],
    'private S3' => [['endpoint' => 'http://10.0.0.5:9000', 'bucket' => 'backups'], 'endpoint'],
    'localhost name' => [['endpoint' => 'http://localhost:9000', 'bucket' => 'backups'], 'endpoint'],
    'missing endpoint' => [['bucket' => 'backups'], 'endpoint'],
    'invalid bucket' => [['endpoint' => 'https://93.184.216.34', 'bucket' => '../backups'], 'bucket'],
    'loopback SFTP' => [['type' => 'sftp', 'endpoint' => 'sftp://127.0.0.1:22/backups'], 'endpoint'],
    'wrong scheme' => [['type' => 'sftp', 'endpoint' => 'http://93.184.216.34/backups'], 'endpoint'],
]);

test('validate accepts backup storages with a public endpoint', function () {
    $bundle = bundleTestMinimalBundle();
    $bundle['s3_storages'] = [
        ['endpoint' => 'https://93.184.216.34', 'bucket' => 'backups'],
        ['type' => 'sftp', 'endpoint' => 'sftp://93.184.216.34:2222/backups', 'bucket' => '/backups'],
    ];

    expect(ServerTransferBundle::validate($bundle)['errors'])->toBe([]);
});

function bundleTestWithResource(string $kind, array $resource): array
{
    $bundle = bundleTestMinimalBundle();
    $bundle['projects'] = [['environments' => [[$kind => [$resource]]]]];

    return $bundle;
}

test('validate rejects Compose files that the API does not accept', function (string $kind, string $field, mixed $compose) {
    $result = ServerTransferBundle::validate(bundleTestWithResource($kind, ['attributes' => [$field => $compose]]));

    expect($result['valid'])->toBeFalse()
        ->and($result['errors'])->toHaveCount(1)
        ->and($result['errors'][0])->toContain("projects.0.environments.0.{$kind}.0.attributes.{$field}");
})->with(['applications', 'services'])
    ->with(['docker_compose_raw', 'docker_compose'])
    ->with([
        'service name' => ["services:\n  'web;x':\n    image: nginx\n"],
        'volume target' => ["services:\n  web:\n    image: nginx\n    volumes:\n      - 'data:/data;x'\n"],
        'network name' => ["services:\n  web:\n    image: nginx\nnetworks:\n  'net;x': {}\n"],
        'no services' => ['version: 3'],
        'invalid YAML' => ['services: [web'],
        'not a string' => [['services' => ['web' => ['image' => 'nginx']]]],
    ]);

test('validate rejects application values that the API does not accept', function (string $field, mixed $value) {
    $result = ServerTransferBundle::validate(bundleTestWithResource('applications', ['attributes' => [$field => $value]]));

    expect($result['valid'])->toBeFalse()
        ->and(implode(' ', $result['errors']))->toContain("projects.0.environments.0.applications.0.attributes.{$field}");
})->with([
    'base directory' => ['base_directory', '/app;x'],
    'base directory with a substitution' => ['base_directory', '/$(x)'],
    'base directory as array' => ['base_directory', ['/app']],
    'publish directory' => ['publish_directory', "/dist\nRUN x"],
    'Dockerfile location' => ['dockerfile_location', '/Dockerfile;x'],
    'Compose location' => ['docker_compose_location', '/docker-compose.yml;x'],
    'Compose location with a space' => ['docker_compose_location', '/docker-compose.yml x'],
    'branch' => ['git_branch', 'main;x'],
    'branch as array' => ['git_branch', ['main']],
    'commit' => ['git_commit_sha', 'HEAD;x'],
    'commit that starts with a hyphen' => ['git_commit_sha', '--x'],
    'build target' => ['dockerfile_target_build', 'prod;x'],
    'image name' => ['docker_registry_image_name', 'nginx;x'],
    'image tag' => ['docker_registry_image_tag', 'latest;x'],
    'run options' => ['custom_docker_run_options', '--cap-add NET_ADMIN;x'],
    'Compose start command' => ['docker_compose_custom_start_command', 'docker compose up -d;x'],
    'Compose build command' => ['docker_compose_custom_build_command', 'docker compose build `x`'],
    'pre-deployment container' => ['pre_deployment_command_container', 'web;x'],
    'post-deployment container' => ['post_deployment_command_container', 'web x'],
]);

test('validate rejects unsafe container names and preview image tags of an application', function (array $application, string $path) {
    $result = ServerTransferBundle::validate(bundleTestWithResource('applications', $application));

    expect($result['valid'])->toBeFalse()
        ->and(implode(' ', $result['errors']))->toContain("projects.0.environments.0.applications.0.{$path}");
})->with([
    'custom name' => [['settings' => ['custom_internal_name' => 'web;x']], 'settings.custom_internal_name'],
    'name prefix' => [['settings' => ['custom_container_name_prefix' => 'web x']], 'settings.custom_container_name_prefix'],
    'name prefix over 30 characters' => [['settings' => ['custom_container_name_prefix' => str_repeat('a', 31)]], 'settings.custom_container_name_prefix'],
    'preview image tag' => [['previews' => [['docker_registry_image_tag' => 'pr-1;x']]], 'previews.0.docker_registry_image_tag'],
]);

test('validate accepts the application and service values that Coolify stores', function (string $kind, array $resource) {
    expect(ServerTransferBundle::validate(bundleTestWithResource($kind, $resource))['errors'])->toBe([]);
})->with([
    'default application' => ['applications', ['attributes' => [
        'base_directory' => '/', 'publish_directory' => null, 'dockerfile_location' => '/Dockerfile', 'docker_compose_location' => '/docker-compose.yaml',
        'git_branch' => 'main', 'git_commit_sha' => 'HEAD', 'docker_compose_raw' => null, 'docker_compose' => null,
    ], 'settings' => ['custom_internal_name' => null, 'custom_container_name_prefix' => null], 'previews' => [['docker_registry_image_tag' => null]]]],
    'empty values' => ['applications', ['attributes' => array_fill_keys([
        'base_directory', 'publish_directory', 'dockerfile_location', 'docker_compose_location', 'git_branch', 'git_commit_sha', 'dockerfile_target_build',
        'docker_registry_image_name', 'docker_registry_image_tag', 'custom_docker_run_options', 'docker_compose_custom_start_command',
        'docker_compose_custom_build_command', 'pre_deployment_command_container', 'post_deployment_command_container', 'docker_compose_raw', 'docker_compose',
    ], '')]],
    'custom application' => ['applications', ['attributes' => [
        'base_directory' => '/apps/web', 'publish_directory' => '/dist', 'dockerfile_location' => '/docker/Dockerfile.prod', 'docker_compose_location' => '/deploy/compose.prod.yml',
        'git_branch' => 'feature/new-page_2', 'git_commit_sha' => '0123456789abcdef0123456789abcdef01234567', 'dockerfile_target_build' => 'production',
        'docker_registry_image_name' => 'ghcr.io/example/app', 'docker_registry_image_tag' => 'v1.2.3',
        'custom_docker_run_options' => '--cap-add=SYS_ADMIN --device=/dev/fuse:/dev/fuse', 'docker_compose_custom_start_command' => 'docker compose -f ./compose.yml up -d',
        'docker_compose_custom_build_command' => 'docker compose build --pull', 'pre_deployment_command_container' => 'web', 'post_deployment_command_container' => 'web-1',
    ], 'settings' => ['custom_internal_name' => 'my-app', 'custom_container_name_prefix' => 'shop'], 'previews' => [['docker_registry_image_tag' => 'pr-1']]]],
    'longest name prefix and a longer custom name' => ['applications', ['settings' => ['custom_container_name_prefix' => str_repeat('a', 30), 'custom_internal_name' => str_repeat('b', 31)]]],
    // Applications from before the check of the UI can have directories without the leading slash.
    'publish directory without a leading slash' => ['applications', ['attributes' => ['publish_directory' => 'dist']]],
    // Build commands from before the check of the UI stay valid, also there.
    'older build command' => ['applications', ['attributes' => ['build_command' => 'npm ci; npm run build']]],
    'service' => ['services', ['attributes' => [
        'docker_compose_raw' => "services:\n  web:\n    image: 'nginx:\${TAG:-latest}'\n    environment:\n      - 'URL=\${SERVICE_URL_WEB}'\n    volumes:\n      - 'data:/data'\n      - './conf:/etc/conf:ro'\n",
        'docker_compose' => "services:\n  web:\n    image: nginx\n    networks:\n      abc123: null\nnetworks:\n  abc123:\n    name: abc123\n    external: true\nvolumes:\n  abc123_data:\n    name: abc123_data\n",
    ]]],
]);
