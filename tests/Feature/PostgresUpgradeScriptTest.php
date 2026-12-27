<?php

use Illuminate\Support\Str;

function runPostgresUpgradeScriptCommand(string $script): array
{
    $root = base_path();
    $workingDirectory = sys_get_temp_dir().'/coolify-postgres-upgrade-test-'.Str::random(12);
    $binDirectory = $workingDirectory.'/bin';

    mkdir($binDirectory, 0777, true);

    file_put_contents($binDirectory.'/docker', <<<'BASH'
#!/bin/bash
if [ "$1" = "inspect" ]; then
    printf '%s\n' "${MOCK_DOCKER_IMAGE}"
    exit 0
fi

if [ "$1" = "compose" ]; then
    printf '%s\n' "${LATEST_IMAGE}" > "${MOCK_LATEST_IMAGE_OUTPUT}"
    exit 0
fi

exit 1
BASH);
    chmod($binDirectory.'/docker', 0755);

    $outputFile = $workingDirectory.'/latest-image.txt';
    $command = sprintf(
        'PATH=%s:$PATH MOCK_LATEST_IMAGE_OUTPUT=%s COOLIFY_POSTGRES_UPGRADE_SOURCE_ONLY=true bash -c %s 2>&1',
        escapeshellarg($binDirectory),
        escapeshellarg($outputFile),
        escapeshellarg('cd '.escapeshellarg($root).'; '.$script),
    );

    exec($command, $output, $exitCode);

    return [$exitCode, implode("\n", $output), is_file($outputFile) ? trim(file_get_contents($outputFile)) : null];
}

it('detects the current Coolify image tag from the running container image', function (string $scriptPath, string $image, string $expectedTag) {
    [$exitCode, $output] = runPostgresUpgradeScriptCommand(sprintf(
        'MOCK_DOCKER_IMAGE=%s; export MOCK_DOCKER_IMAGE; source %s; current_coolify_image_tag',
        escapeshellarg($image),
        escapeshellarg($scriptPath),
    ));

    expect($exitCode)->toBe(0)
        ->and($output)->toBe($expectedTag);
})->with([
    'scripts standard registry image' => ['scripts/upgrade-postgres.sh', 'ghcr.io/coollabsio/coolify:4.0.0-beta.420', '4.0.0-beta.420'],
    'scripts registry with port' => ['scripts/upgrade-postgres.sh', 'registry.example.com:5000/coollabsio/coolify:4.0.1', '4.0.1'],
    'scripts digest suffix' => ['scripts/upgrade-postgres.sh', 'ghcr.io/coollabsio/coolify:4.0.2@sha256:abcdef', '4.0.2'],
]);

it('passes the preserved Coolify image tag to docker compose when starting the stack', function (string $scriptPath) {
    [$exitCode, $output, $latestImage] = runPostgresUpgradeScriptCommand(
        sprintf('source %s; start_stack 4.0.0-beta.420', escapeshellarg($scriptPath)),
    );

    expect($exitCode)->toBe(0)
        ->and($output)->toBe('')
        ->and($latestImage)->toBe('4.0.0-beta.420');
})->with([
    'release script' => 'scripts/upgrade-postgres.sh',
]);

it('stops the upgrade when the dump is restored with errors', function (string $psqlOutput, int $expectedExitCode) {
    [$exitCode] = runPostgresUpgradeScriptCommand(sprintf(
        'source scripts/upgrade-postgres.sh; directory=$(mktemp -d); LOGFILE="$directory/upgrade.log"; DUMP_FILE="$directory/dump.sql.gz"; echo "SELECT 1;" | gzip > "$DUMP_FILE"; docker() { if [ "$1" = "exec" ]; then cat > /dev/null; printf "%%s\n" %s; fi; }; restore_dump',
        escapeshellarg($psqlOutput),
    ));

    expect($exitCode)->toBe($expectedExitCode);
})->with([
    'no errors' => ['CREATE TABLE', 0],
    'postgres role exists in the new cluster' => ['ERROR:  role "postgres" already exists', 0],
    'lost table data' => ["ERROR:  role \"postgres\" already exists\nERROR:  invalid input syntax for type json", 1],
]);

it('rolls back with metadata that has the volume of PostgreSQL 18 twice', function () {
    [$exitCode, $output] = runPostgresUpgradeScriptCommand(<<<'BASH'
        source scripts/upgrade-postgres.sh
        directory=$(mktemp -d); LOGFILE="$directory/upgrade.log"; ROLLBACK_FILE="$directory/rollback.env"; OVERRIDE_FILE="$directory/override.yml"
        printf '%s\n' "PREVIOUS_IMAGE='postgres:18-alpine'" "PREVIOUS_VOLUME='coolify-db-pg18coolify-db-pg18'" "PREVIOUS_MOUNT_PATH='/var/lib/postgresql/var/lib/postgresql/data'" "PREVIOUS_OVERRIDE_PRESENT='true'" > "$ROLLBACK_FILE"
        validate_common_requirements() { :; }
        start_stack() { :; }
        docker() { if [ "$1 $2" = "volume inspect" ]; then [ "$3" = "coolify-db-pg18" ]; fi; }
        rollback_postgres > /dev/null
        cat "$OVERRIDE_FILE"
        BASH);

    expect($exitCode)->toBe(0)
        ->and($output)->toBe(<<<'YAML'
            services:
              postgres:
                image: "postgres:18-alpine"
                volumes:
                  - coolify-db:/var/lib/postgresql
            volumes:
              coolify-db:
                name: "coolify-db-pg18"
                external: true
            YAML);
});
