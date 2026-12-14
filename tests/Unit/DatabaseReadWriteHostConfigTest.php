<?php

function databaseConfigWithEnvironment(array $overrides): array
{
    $keys = [
        'DB_HOST',
        'DB_READ_HOST',
        'DB_WRITE_HOST',
    ];

    // Laravel's environment repository is immutable, so it cannot replace a variable that the
    // process has already (phpunit.pgsql.xml sets DB_HOST). Change the sources that it reads.
    $original = [];
    foreach ($keys as $key) {
        $original[$key] = [$_SERVER[$key] ?? null, $_ENV[$key] ?? null, getenv($key)];
        unset($_SERVER[$key], $_ENV[$key]);
        putenv($key);
    }

    try {
        foreach ($overrides as $key => $value) {
            $_SERVER[$key] = $_ENV[$key] = (string) $value;
            putenv("{$key}={$value}");
        }

        return require __DIR__.'/../../config/database.php';
    } finally {
        foreach ($keys as $key) {
            [$server, $env, $putenv] = $original[$key];
            unset($_SERVER[$key], $_ENV[$key]);
            putenv($key);
            if ($server !== null) {
                $_SERVER[$key] = $server;
            }
            if ($env !== null) {
                $_ENV[$key] = $env;
            }
            if ($putenv !== false) {
                putenv("{$key}={$putenv}");
            }
        }
    }
}

it('trims and filters read hosts from comma separated values', function () {
    $config = databaseConfigWithEnvironment([
        'DB_READ_HOST' => ' read-1, read-2, ',
    ]);

    expect($config['connections']['pgsql']['read']['host'])->toBe(['read-1', 'read-2']);
});

it('falls back to db host when write host is empty', function () {
    $config = databaseConfigWithEnvironment([
        'DB_HOST' => 'primary-db',
        'DB_READ_HOST' => 'read-db',
        'DB_WRITE_HOST' => '',
    ]);

    expect($config['connections']['pgsql']['write']['host'])->toBe(['primary-db']);
});

it('falls back to the default host when write host and db host are empty', function () {
    $config = databaseConfigWithEnvironment([
        'DB_HOST' => '',
        'DB_READ_HOST' => 'read-db',
        'DB_WRITE_HOST' => '',
    ]);

    expect($config['connections']['pgsql']['write']['host'])->toBe(['coolify-db']);
});
