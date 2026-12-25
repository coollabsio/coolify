<?php

namespace Tests\Support;

use Closure;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use RuntimeException;

/**
 * Makes equal databases for a PHP and a Go run. scripts/laravel-go-containers.sh starts the disposable server.
 *
 * Seed fixtures once in a clone of template(), then clone the seeded database for each runtime. PostgreSQL copies
 * tables, sequences, and constraints exactly.
 */
final class LaravelGoDatabases
{
    private const TEMPLATE = 'laravel_go_template';

    /** @var array<string, string> */
    private static array $seeded = [];

    /**
     * The database with all migrations and no other data. The dump is kept between runs until a migration changes.
     */
    public static function template(): string
    {
        if (self::exists(self::TEMPLATE)) {
            return self::TEMPLATE;
        }
        $files = glob(database_path('{migrations,schema}/*'), GLOB_BRACE);
        $hash = hash('sha256', implode("\n", array_map(fn (string $file) => basename($file).hash_file('sha256', $file), $files)));
        $directory = (getenv('XDG_CACHE_HOME') ?: getenv('HOME').'/.cache').'/coolify-laravel-go';
        $dump = "$directory/$hash.dump";

        self::server('CREATE DATABASE '.self::TEMPLATE);
        if (is_file($dump)) {
            self::pg('pg_restore --exit-on-error -d '.self::TEMPLATE.' < '.escapeshellarg($dump));

            return self::TEMPLATE;
        }
        $previous = config('database.connections.pgsql.database');
        self::use(self::TEMPLATE);
        if (Artisan::call('migrate', ['--force' => true]) !== 0) {
            throw new RuntimeException('The migrations failed: '.Artisan::output());
        }
        self::use($previous);
        if (getenv('LARAVEL_GO_COMPOSE_VERSION')) {
            return self::TEMPLATE; // The dump would keep the trigger of the version.
        }
        if (! is_dir($directory)) {
            mkdir($directory, 0700, true);
        }
        $partial = tempnam($directory, 'partial');
        self::pg('pg_dump -Fc -d '.self::TEMPLATE.' > '.escapeshellarg($partial));
        rename($partial, $dump);

        return self::TEMPLATE;
    }

    /**
     * A database with the rows of $seed. It runs once for each key, because factories use random values.
     */
    public static function seeded(string $key, Closure $seed): string
    {
        if (! isset(self::$seeded[$key])) {
            $database = self::clone(self::template());
            self::use($database);
            $seed();
            self::$seeded[$key] = $database;
        }

        return self::$seeded[$key];
    }

    /**
     * Copy a database. This ends its connections; Laravel connects again on the next query.
     */
    public static function clone(string $source): string
    {
        $name = 'laravel_go_'.Str::lower(Str::random(12));
        if (config('database.connections.pgsql.database') === $source) {
            DB::purge('pgsql');
        }
        self::server("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '$source' AND pid <> pg_backend_pid()");
        self::server("CREATE DATABASE $name TEMPLATE $source");

        return $name;
    }

    /**
     * Use the database for all PHP queries of this process.
     */
    public static function use(string $database): void
    {
        config(['database.connections.pgsql.database' => $database, 'database.connections.pgsql.search_path' => 'public']);
        DB::purge('pgsql');
    }

    /**
     * DATABASE_URL for the Go process.
     */
    public static function url(string $database): string
    {
        $db = config('database.connections.pgsql');

        return sprintf('postgres://%s:%s@%s:%s/%s?sslmode=disable', rawurlencode($db['username']), rawurlencode($db['password']), $db['host'], $db['port'], $database);
    }

    public static function drop(string $database): void
    {
        self::server("DROP DATABASE IF EXISTS $database WITH (FORCE)");
    }

    private static function exists(string $database): bool
    {
        return self::server("SELECT 1 FROM pg_database WHERE datname = '$database'") !== [];
    }

    /**
     * @return array<int, mixed>
     */
    private static function server(string $sql): array
    {
        self::container();
        config(['database.connections.laravel_go_server' => ['database' => 'postgres', 'search_path' => 'public'] + config('database.connections.pgsql')]);

        return DB::connection('laravel_go_server')->select($sql);
    }

    private static function pg(string $command): void
    {
        exec('docker exec -i -e PGUSER=postgres '.escapeshellarg(self::container())." $command 2>&1", $output, $status);
        if ($status !== 0) {
            throw new RuntimeException("[$command] failed: ".implode("\n", $output));
        }
    }

    private static function container(): string
    {
        return getenv('LARAVEL_GO_PG_CONTAINER') ?: throw new RuntimeException('Run this through a script that sources scripts/laravel-go-containers.sh.');
    }
}
