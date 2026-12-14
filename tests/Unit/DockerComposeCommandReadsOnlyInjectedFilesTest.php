<?php

/**
 * A preview that can come from a fork runs a custom Docker Compose command only when the command reads no
 * file of the checkout besides the Compose file and the .env file that Coolify passes to it.
 */
it('accepts only one docker compose command without its own file options', function (string $command, bool $readsOnlyInjectedFiles) {
    expect(dockerComposeCommandReadsOnlyInjectedFiles($command))->toBe($readsOnlyInjectedFiles);
})->with([
    'up' => ['docker compose up -d', true],
    'up with flags' => ['docker compose up -d --remove-orphans --force-recreate', true],
    'build with a profile' => ['docker compose --profile web build --pull', true],
    'second compose file' => ['docker compose -f docker-compose.yaml -f docker-compose.prod.yml up -d', false],
    'file option with equals sign' => ['docker compose --file=docker-compose.prod.yml up -d', false],
    'file option joined to its value' => ['docker compose -fdocker-compose.prod.yml up -d', false],
    'file option in a group of short options' => ['docker compose -pf app docker-compose.prod.yml up -d', false],
    'quoted file option' => ['docker compose "-f" docker-compose.prod.yml up -d', false],
    'env file' => ['docker compose --env-file .env.fork up -d', false],
    'project directory' => ['docker compose --project-directory=./fork up -d', false],
    'chained' => ['docker compose pull && docker compose up -d', false],
    'or chain' => ['docker compose up -d || docker compose up -d', false],
    'environment prefix' => ['COMPOSE_FILE=docker-compose.prod.yml docker compose up -d', false],
    'other program' => ['make up', false],
]);
