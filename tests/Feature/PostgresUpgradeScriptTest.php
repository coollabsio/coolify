<?php

use Illuminate\Support\Facades\File;
use Illuminate\Support\Facades\Process;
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

if [ "$1" = "exec" ]; then
    case "$*" in
        *PGPASSWORD=*) exit "${MOCK_PASSWORD_LOGIN_EXIT_CODE}" ;;
        *) exit "${MOCK_PASSWORDLESS_LOGIN_EXIT_CODE}" ;;
    esac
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

it('accepts the upgraded database only when network connections need the password', function (int $passwordLogin, int $passwordlessLogin, int $expectedExitCode, string $expectedOutput) {
    [$exitCode, $output] = runPostgresUpgradeScriptCommand(sprintf(
        'export MOCK_PASSWORD_LOGIN_EXIT_CODE=%d MOCK_PASSWORDLESS_LOGIN_EXIT_CODE=%d; source scripts/upgrade-postgres.sh; LOGFILE=/dev/null; DB_USERNAME=coolify; DB_DATABASE=coolify; verify_network_authentication',
        $passwordLogin,
        $passwordlessLogin,
    ));

    expect($exitCode)->toBe($expectedExitCode)
        ->and($output)->toContain($expectedOutput);
})->with([
    'password required' => [0, 2, 0, ''],
    'passwordless login accepted' => [0, 0, 1, 'accepts network connections without a password'],
    'password rejected' => [2, 2, 1, 'does not accept the DB_PASSWORD'],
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

/**
 * Runs a whole upgrade or rollback against a mocked Docker CLI.
 *
 * @return array{exitCode: int, output: string, changes: list<string>} "changes" lists the Docker calls that change containers, volumes, or the stack
 */
function runPostgresMigration(string $function, bool $composeAvailable): array
{
    $workingDirectory = sys_get_temp_dir().'/coolify-postgres-upgrade-test-'.Str::random(12);
    $binDirectory = $workingDirectory.'/bin';
    $callsFile = $workingDirectory.'/docker-calls.txt';

    File::makeDirectory($binDirectory, 0755, true);
    File::put($callsFile, '');
    File::put($workingDirectory.'/.env', "DB_USERNAME=coolify\nDB_PASSWORD=secret\nDB_DATABASE=coolify\n");
    File::put($workingDirectory.'/postgres-upgrade-rollback.env', <<<'ENV'
PREVIOUS_IMAGE='postgres:15-alpine'
PREVIOUS_VOLUME='coolify-db'
PREVIOUS_MOUNT_PATH='/var/lib/postgresql/data'
PREVIOUS_OVERRIDE_PRESENT='false'
UPGRADED_VOLUME='coolify-db-pg19'
ENV);
    File::put($binDirectory.'/docker', <<<'BASH'
#!/bin/bash
printf '%s\n' "$*" >> "$MOCK_DOCKER_CALLS"

case "$*" in
    'compose version') exit "$MOCK_COMPOSE_EXIT_CODE" ;;
    'volume inspect coolify-db-pg19') exit 1 ;;
    'ps '*) printf '%s\n' coolify coolify-db ;;
    'inspect coolify '*) echo 'ghcr.io/coollabsio/coolify:4.5.0' ;;
    'inspect coolify-db '*.Config.Image*) echo 'postgres:15-alpine' ;;
    'inspect coolify-db '*.Name*) echo 'coolify-db' ;;
    'inspect coolify-db '*.Destination*) echo '/var/lib/postgresql/data' ;;
    *'SHOW server_version_num;') echo '150004' ;;
    'exec coolify-db psql -w -h coolify-db '*) exit 2 ;;
    *'SELECT 1;') echo '1' ;;
    *pg_database_size*) echo '1024' ;;
    'info --format '*) echo '/' ;;
    'run --rm '*' --version') echo 'postgres (PostgreSQL) 19.0' ;;
    *pg_dumpall*) echo '-- dump' ;;
    'exec -i '*' -At') cat >/dev/null; echo 'public.users|1' ;;
    'exec -i '*) cat >/dev/null ;;
esac
BASH);
    File::chmod($binDirectory.'/docker', 0755);

    $script = <<<'BASH'
source scripts/upgrade-postgres.sh
SOURCE_DIR="$MOCK_SOURCE_DIR"
ENV_FILE="$SOURCE_DIR/.env"
BACKUP_DIR="$SOURCE_DIR/backups"
OVERRIDE_FILE="$SOURCE_DIR/docker-compose.postgres-upgrade.yml"
ROLLBACK_FILE="$SOURCE_DIR/postgres-upgrade-rollback.env"
LOGFILE="$SOURCE_DIR/upgrade.log"
DUMP_FILE="$BACKUP_DIR/dump.sql.gz"
TEMP_CONTAINER='temporary-restore'
BASH;

    try {
        $result = Process::path(base_path())
            ->env([
                'PATH' => $binDirectory.':'.getenv('PATH'),
                'COOLIFY_POSTGRES_UPGRADE_SOURCE_ONLY' => 'true',
                'COOLIFY_POSTGRES_TARGET_IMAGE' => 'postgres:19-alpine',
                'COOLIFY_POSTGRES_TARGET_VOLUME' => 'coolify-db-pg19',
                'MOCK_SOURCE_DIR' => $workingDirectory,
                'MOCK_DOCKER_CALLS' => $callsFile,
                'MOCK_COMPOSE_EXIT_CODE' => $composeAvailable ? '0' : '1',
            ])
            ->run(['bash', '-c', $script."\n".$function]);

        $changes = collect(explode("\n", trim(File::get($callsFile))))
            ->filter(fn (string $call): bool => preg_match('/^(start|stop|rm|run|volume create|compose .* up) ?/', $call) === 1)
            // The exit trap always removes the temporary restore container.
            ->reject(fn (string $call): bool => $call === 'rm -f temporary-restore')
            ->values()
            ->all();

        return [
            'exitCode' => $result->exitCode(),
            'output' => $result->output().$result->errorOutput(),
            'changes' => $changes,
        ];
    } finally {
        File::deleteDirectory($workingDirectory);
    }
}

it('changes no container or volume when the Docker Compose plugin is missing', function (string $function) {
    $result = runPostgresMigration($function, composeAvailable: false);

    expect($result['exitCode'])->toBe(1)
        ->and($result['output'])->toContain('ERROR: The Docker Compose plugin is required.')
        ->and($result['changes'])->toBe([]);
})->with([
    'upgrade' => 'upgrade_postgres',
    'rollback' => 'rollback_postgres',
]);

it('replaces the database container when the Docker Compose plugin is available', function (string $function, array $expectedChanges, string $expectedOutput) {
    $result = runPostgresMigration($function, composeAvailable: true);

    expect($result['exitCode'])->toBe(0, $result['output'])
        ->and($result['output'])->toContain($expectedOutput)
        ->and($result['changes'])->toContain(...$expectedChanges);
})->with([
    'upgrade' => ['upgrade_postgres', ['stop coolify', 'volume create coolify-db-pg19', 'rm -f coolify-db'], 'upgrade completed successfully'],
    'rollback' => ['rollback_postgres', ['stop coolify', 'rm -f coolify-db'], 'Rollback completed successfully'],
]);
