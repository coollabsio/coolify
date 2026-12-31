<?php

namespace App\Actions\Database;

use App\Models\Server;
use App\Models\ServiceDatabase;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Notifications\Container\ContainerRestarted;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;
use Lorisleiva\Actions\Decorators\JobDecorator;
use Symfony\Component\Yaml\Yaml;

class StartDatabaseProxy
{
    use AsAction;

    /**
     * Version of the generated proxy configuration. Raise it when the configuration changes, so the
     * status checks recreate proxies that an older Coolify version started with the old configuration.
     */
    public const CONFIG_VERSION = '3';

    public const CONFIG_VERSION_LABEL = 'coolify.databaseProxyConfigVersion';

    /**
     * True when a running proxy has an older configuration and no recreation was claimed in the last
     * ten minutes. The claim stops a busy queue from recreating the proxy again before the first run.
     */
    public static function claimOutdatedRefresh(string $databaseUuid, mixed $labels): bool
    {
        if ((string) collect($labels)->get(self::CONFIG_VERSION_LABEL) === self::CONFIG_VERSION) {
            return false;
        }

        return Cache::add("database-proxy-refresh:{$databaseUuid}", true, now()->addMinutes(10));
    }

    public function configureJob(JobDecorator $job): void
    {
        $job->onQueue(deployment_queue());
    }

    public function handle(StandaloneRedis|StandalonePostgresql|StandaloneMongodb|StandaloneMysql|StandaloneMariadb|StandaloneKeydb|StandaloneDragonfly|StandaloneClickhouse|ServiceDatabase $database)
    {
        // Without a public port there is nothing to publish. The server status checks run this for
        // every database marked public, so a row without a port must not fail them.
        $publicDatabase = $database->newQuery()
            ->whereKey($database->getKey())
            ->where('is_public', true)
            ->where('public_port', $database->public_port);

        if (blank($database->public_port) || ! $publicDatabase->exists()) {
            return;
        }

        $databaseType = $database->database_type;
        $network = data_get($database, 'destination.network');
        $server = data_get($database, 'destination.server');
        $containerName = data_get($database, 'uuid');
        $proxyContainerName = "{$database->uuid}-proxy";
        $isSSLEnabled = $database->enable_ssl ?? false;

        if ($database->getMorphClass() === ServiceDatabase::class) {
            $databaseType = $database->databaseType();
            $network = $database->service->uuid;
            $server = data_get($database, 'service.destination.server');
            $containerName = "{$database->name}-{$database->service->uuid}";
            // The name goes into nginx.conf. A server import stored names without a check before.
            if (! ValidationPatterns::isValidContainerName($containerName)) {
                throw new \Exception('The database name is not a valid container name.');
            }
        }
        $internalPort = match ($databaseType) {
            'standalone-mariadb', 'standalone-mysql' => 3306,
            'standalone-postgresql', 'standalone-supabase/postgres' => 5432,
            'standalone-redis', 'standalone-keydb', 'standalone-dragonfly' => 6379,
            'standalone-clickhouse' => 9000,
            'standalone-mongodb' => 27017,
            default => throw new \Exception("Unsupported database type: $databaseType"),
        };
        if ($isSSLEnabled) {
            $internalPort = match ($databaseType) {
                'standalone-redis', 'standalone-keydb', 'standalone-dragonfly' => 6380,
                default => $internalPort,
            };
        }

        $configuration_dir = database_proxy_dir($database->uuid);
        $host_configuration_dir = devHostDockerPath($server, $configuration_dir);
        $timeoutConfig = $this->buildProxyTimeoutConfig($database->public_port_timeout);
        $listenConfig = $this->buildListenConfig($database->public_port, $this->isNetworkIpv6Enabled($network, $server));
        $upstreamConfig = $this->buildUpstreamConfig($containerName, $internalPort);
        // A fixed worker count: `auto` starts one worker per host CPU, and each worker reserves Linux
        // AIO events, so many proxies on a large host use up fs.aio-max-nr (shared with MySQL/InnoDB).
        $nginxconf = <<<EOF
    user  nginx;
    worker_processes  2;

    error_log  /var/log/nginx/error.log;

    events {
        worker_connections  1024;
    }
    stream {
       resolver 127.0.0.11 valid=10s;
       server {
            $listenConfig
            $upstreamConfig
            $timeoutConfig
       }
    }
    EOF;
        $docker_compose = [
            'services' => [
                $proxyContainerName => [
                    'image' => 'nginx:stable-alpine',
                    'container_name' => $proxyContainerName,
                    'restart' => RESTART_MODE,
                    'labels' => [
                        self::CONFIG_VERSION_LABEL => self::CONFIG_VERSION,
                    ],
                    'ports' => [
                        "$database->public_port:$database->public_port",
                    ],
                    'networks' => [
                        $network,
                    ],
                    'volumes' => [
                        [
                            'type' => 'bind',
                            'source' => "$host_configuration_dir/nginx.conf",
                            'target' => '/etc/nginx/nginx.conf',
                        ],
                    ],
                    'healthcheck' => [
                        'test' => ['CMD', 'stat', '/etc/nginx/nginx.conf'],
                        'interval' => '5s',
                        'timeout' => '5s',
                        'retries' => 3,
                        'start_period' => '1s',
                    ],
                ],
            ],
            'networks' => [
                $network => [
                    'external' => true,
                    'name' => $network,
                    'attachable' => true,
                ],
            ],
        ];
        $dockercompose_base64 = base64_encode(Yaml::dump($docker_compose, 4, 2));
        $nginxconf_base64 = base64_encode($nginxconf);

        try {
            instant_remote_process([
                "mkdir -p $configuration_dir",
                "echo '{$nginxconf_base64}' | base64 -d | tee $configuration_dir/nginx.conf > /dev/null",
                "echo '{$dockercompose_base64}' | base64 -d | tee $configuration_dir/docker-compose.yaml > /dev/null",
                // Pass -f so Compose uses only the file that Coolify wrote.
                "docker compose --project-directory {$configuration_dir} -f {$configuration_dir}/docker-compose.yaml pull",
            ], $server);

            // Stop takes the same row lock. Keep it from the final visibility check through Compose startup.
            DB::transaction(function () use ($publicDatabase, $server, $proxyContainerName, $configuration_dir) {
                if (! $publicDatabase->lockForUpdate()->first(['id'])) {
                    return;
                }

                instant_remote_process([
                    dockerRemoveCommand($proxyContainerName),
                    "docker compose --project-directory {$configuration_dir} -f {$configuration_dir}/docker-compose.yaml up -d",
                ], $server);
            });
        } catch (\RuntimeException $e) {
            if ($this->isNonTransientError($e->getMessage())) {
                $database->update(['is_public' => false]);

                $team = data_get($database, 'environment.project.team')
                    ?? data_get($database, 'service.environment.project.team');

                $team?->notify(
                    new ContainerRestarted(
                        "TCP Proxy for {$database->name} database has been disabled due to error: {$e->getMessage()}",
                        $server,
                    )
                );

                return;
            }

            throw $e;
        }
    }

    private function isNonTransientError(string $message): bool
    {
        $nonTransientPatterns = [
            'port is already allocated',
            'address already in use',
            'Bind for',
        ];

        foreach ($nonTransientPatterns as $pattern) {
            if (str_contains($message, $pattern)) {
                return true;
            }
        }

        return false;
    }

    /**
     * Docker publishes the port on [::] too and forwards it to the container's IPv6 address
     * when the network has IPv6 enabled, so nginx must listen there as well.
     */
    private function isNetworkIpv6Enabled(string $network, Server $server): bool
    {
        $safeNetwork = escapeshellarg($network);
        $output = instant_remote_process(["docker network inspect {$safeNetwork} --format '{{.EnableIPv6}}'"], $server, false);

        return trim((string) $output) === 'true';
    }

    private function buildListenConfig(int $port, bool $ipv6Enabled): string
    {
        if (! $ipv6Enabled) {
            return "listen {$port};";
        }

        return "listen {$port};\n        listen [::]:{$port};";
    }

    /**
     * The upstream is a variable so nginx resolves it through Docker's DNS on new connections.
     * A literal host is resolved only once at startup, so a restarted database with a new IP would break the proxy.
     */
    private function buildUpstreamConfig(string $host, int $port): string
    {
        return "set \$upstream {$host}:{$port};\n        proxy_pass \$upstream;";
    }

    private function buildProxyTimeoutConfig(?int $timeout): string
    {
        if ($timeout === null || $timeout < 1) {
            $timeout = 3600;
        }

        return "proxy_timeout {$timeout}s;";
    }
}
