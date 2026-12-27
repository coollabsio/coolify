<?php

/**
 * Runs a program with the environment that Laravel gives to a Go service: php laravel.php <program> [argument...]
 *
 * The Go service gets the values that PHP uses, from the configuration of Laravel. No password is in an argument or a
 * file, and an error shows no value.
 */

use Dotenv\Dotenv;
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Support\ConfigurationUrlParser;

$root = getenv('COOLIFY_ROOT') ?: '/var/www/html';

/** @param  array<string, mixed>  $server */
function goServiceUrl(string $scheme, array $server, string $host, string|int $port, string $path): string
{
    $user = rawurlencode((string) ($server['username'] ?? ''));
    $password = rawurlencode((string) ($server['password'] ?? ''));
    $login = $user === '' && $password === '' ? '' : "$user:$password@";
    $host = str_contains($host, ':') ? "[$host]" : $host;

    return "$scheme://$login$host:$port/".rawurlencode($path);
}

/** @return array<string, string> */
function goServiceEnvironment(string $root): array
{
    require $root.'/vendor/autoload.php';
    $app = require $root.'/bootstrap/app.php';
    $app->make(Kernel::class)->bootstrap();
    if ($app->configurationIsCached()) {
        // Laravel does not read .env then. The variables of the container win.
        Dotenv::createUnsafeImmutable($root)->safeLoad();
    }

    $parser = new ConfigurationUrlParser;
    $database = $parser->parseConfiguration(config('database.connections.'.config('database.default')));
    if ($database['driver'] !== 'pgsql') {
        throw new DomainException('The Go services need PostgreSQL.');
    }
    // A primary with replicas: Go uses only the primary.
    $database = array_merge($database, $database['write'] ?? []);
    $host = is_array($database['host']) ? $database['host'][0] : $database['host'];
    $query = array_filter(['sslmode' => $database['sslmode'] ?? null, 'search_path' => $database['search_path'] ?? null]);

    $redis = function (string $connection) use ($parser): string {
        $server = $parser->parseConfiguration(config("database.redis.$connection")
            ?? throw new DomainException('The Go services do not support a Redis cluster.'));
        $host = preg_replace('~^(tls|tcp)://~', '', $server['host'], 1);
        $tls = str_starts_with($server['host'], 'tls://') || in_array($server['driver'] ?? $server['scheme'] ?? null, ['tls', 'rediss'], true);

        return goServiceUrl($tls ? 'rediss' : 'redis', $server, $host, $server['port'] ?? 6379, (string) ($server['database'] ?? 0));
    };
    $prefix = config('database.redis.options.prefix');

    return array_map(strval(...), [
        'COOLIFY_ROOT' => $root,
        'COOLIFY_VERSION' => config('constants.coolify.version'),
        'COOLIFY_CLOUD' => isCloud() ? 'true' : 'false',
        'APP_ENV' => config('app.env'),
        'APP_NAME' => config('app.name'),
        'APP_URL' => config('app.url'),
        'APP_KEY' => config('app.key'),
        'APP_PREVIOUS_KEYS' => implode(',', config('app.previous_keys', [])),
        'DATABASE_URL' => goServiceUrl('postgres', $database, $host, $database['port'] ?? 5432, $database['database']).($query ? '?'.http_build_query($query) : ''),
        'COOLIFY_CACHE_URL' => $redis(config('cache.stores.redis.connection')),
        'COOLIFY_QUEUE_URL' => $redis(config('queue.connections.redis.connection')),
        'REDIS_PREFIX' => $prefix,
        'CACHE_PREFIX' => config('cache.prefix'),
        'HORIZON_PREFIX' => config('horizon.prefix'),
        'SESSION_DRIVER' => config('session.driver'),
        'SESSION_COOKIE' => config('session.cookie'),
        'SESSION_LIFETIME' => config('session.lifetime'),
        'API_RATE_LIMIT' => config('api.rate_limit'),
        'API_FAILED_REQUEST_RATE_LIMIT' => config('api.failed_request_rate_limit'),
        // The access checks of the write routes need the read routes and the shared caches.
        'COOLIFY_EXTENDED_API' => 'true',
        'COOLIFY_API_EFFECTS' => 'true',
        'COOLIFY_API_WRITES' => 'true',
        'COOLIFY_PROJECT_WRITES' => 'true',
    ]) + getenv();
}

try {
    $environment = goServiceEnvironment($root);
} catch (DomainException $e) {
    fwrite(STDERR, 'Go service: '.$e->getMessage()."\n");
    exit(1);
} catch (Throwable $e) {
    // The message can have a password.
    fwrite(STDERR, 'Go service: cannot read the configuration ('.$e::class.")\n");
    exit(1);
}
chdir($root);
pcntl_exec($argv[1], array_slice($argv, 2), $environment);
exit(1);
