<?php

namespace App\Actions\Database;

use App\Actions\Shared\EnsureContentFilesOnServer;
use App\Exceptions\DatabaseStartException;
use App\Helpers\SslHelper;
use App\Models\SslCertificate;
use App\Models\StandaloneRedis;
use App\Support\DatabaseGeneralSettings;
use App\Traits\ExecutesDatabaseStartCommands;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Activitylog\Models\Activity;
use Symfony\Component\Yaml\Yaml;

class StartRedis
{
    use AsAction, ExecutesDatabaseStartCommands;

    public StandaloneRedis $database;

    public array $commands = [];

    public string $configuration_dir;

    private ?SslCertificate $ssl_certificate = null;

    private string $resolvedRedisPassword = '';

    private bool $redisPasswordFromSecretManager = false;

    private ?string $resolvedRedisUsername = null;

    public function handle(StandaloneRedis $database, ?Activity $activity = null)
    {
        $this->database = $database;

        $container_name = $this->database->uuid;
        $this->configuration_dir = database_configuration_dir().'/'.$container_name;

        $this->commands = [
            "echo 'Starting database.'",
            "echo 'Creating directories.'",
            ...closeDataDirectoryCommands($this->database->destination->server),
            "mkdir -p $this->configuration_dir",
            "echo 'Directories created successfully.'",
        ];

        if (! $this->database->enable_ssl) {
            $this->commands[] = "rm -rf $this->configuration_dir/ssl";
            $this->database->sslCertificates()->delete();
            $this->database->fileStorages()
                ->where('resource_type', $this->database->getMorphClass())
                ->where('resource_id', $this->database->id)
                ->get()
                ->filter(function ($storage) {
                    return in_array($storage->mount_path, [
                        '/etc/redis/certs/server.crt',
                        '/etc/redis/certs/server.key',
                    ]);
                })
                ->each(function ($storage) {
                    $storage->delete();
                });
        } else {
            $this->commands[] = "echo 'Setting up SSL for this database.'";
            $this->commands[] = "mkdir -p $this->configuration_dir/ssl";

            $server = $this->database->destination->server;
            $caCert = $server->ensureCaCertificate() ?? throw DatabaseStartException::missingCaCertificate();
            array_push($this->commands, ...SslHelper::caCertificateFileCommands($caCert->ssl_certificate));

            $this->ssl_certificate = $this->database->sslCertificates()->first();

            if (! $this->ssl_certificate) {
                $this->commands[] = "echo 'No SSL certificate found, generating new SSL certificate for this database.'";
                $this->ssl_certificate = SslHelper::generateSslCertificate(
                    commonName: $this->database->uuid,
                    resourceType: $this->database->getMorphClass(),
                    resourceId: $this->database->id,
                    serverId: $server->id,
                    caCert: $caCert->ssl_certificate,
                    caKey: $caCert->ssl_private_key,
                    configurationDir: $this->configuration_dir,
                    mountPath: '/etc/redis/certs',
                );
            }
        }

        $persistent_storages = $this->generate_local_persistent_volumes();
        $persistent_file_volumes = $this->database->fileStorages()->get();
        array_push($this->commands, ...EnsureContentFilesOnServer::echoCommands($persistent_file_volumes, $this->database->destination->server));
        $volume_names = $this->generate_local_persistent_volumes_only_volume_names();
        $environment_variables = $this->generate_environment_variables();
        $this->add_custom_redis();

        $startCommand = $this->buildStartCommand();

        $docker_compose = [
            'services' => [
                $container_name => [
                    'image' => $this->database->image,
                    'command' => $startCommand,
                    'container_name' => $container_name,
                    'environment' => $environment_variables,
                    'restart' => RESTART_MODE,
                    'networks' => [
                        $this->database->destination->network,
                    ],
                    'labels' => defaultDatabaseLabels($this->database)->toArray(),
                    'healthcheck' => $this->database->healthCheckConfiguration($this->healthCheckCommand()),
                    'mem_limit' => $this->database->limits_memory,
                    'memswap_limit' => $this->database->limits_memory_swap,
                    'mem_swappiness' => $this->database->limits_memory_swappiness,
                    'mem_reservation' => $this->database->limits_memory_reservation,
                    'cpus' => (float) $this->database->limits_cpus,
                    'cpu_shares' => $this->database->limits_cpu_shares,
                ],
            ],
            'networks' => [
                $this->database->destination->network => [
                    'external' => true,
                    'name' => $this->database->destination->network,
                    'attachable' => true,
                ],
            ],
        ];

        if (! is_null($this->database->limits_cpuset)) {
            data_set($docker_compose, "services.{$container_name}.cpuset", $this->database->limits_cpuset);
        }

        if ($this->database->destination->server->isLogDrainEnabled() && $this->database->isLogDrainEnabled()) {
            $docker_compose['services'][$container_name]['logging'] = generate_log_drain_configuration($this->database->destination->server);
        }

        if (count($this->database->ports_mappings_array) > 0) {
            $docker_compose['services'][$container_name]['ports'] = $this->database->ports_mappings_array;
        }

        $docker_compose['services'][$container_name]['volumes'] ??= [];

        if (count($persistent_storages) > 0) {
            $docker_compose['services'][$container_name]['volumes'] = array_merge(
                $docker_compose['services'][$container_name]['volumes'],
                $persistent_storages
            );
        }

        if (count($persistent_file_volumes) > 0) {
            $docker_compose['services'][$container_name]['volumes'] = array_merge(
                $docker_compose['services'][$container_name]['volumes'],
                $persistent_file_volumes->map(function ($item) {
                    return "$item->fs_path:$item->mount_path";
                })->toArray()
            );
        }

        if (count($volume_names) > 0) {
            $docker_compose['volumes'] = $volume_names;
        }

        if ($this->database->enable_ssl) {
            $docker_compose['services'][$container_name]['volumes'] = array_merge(
                $docker_compose['services'][$container_name]['volumes'] ?? [],
                [
                    [
                        'type' => 'bind',
                        'source' => '/data/coolify/ssl/coolify-ca.crt',
                        'target' => '/etc/redis/certs/coolify-ca.crt',
                        'read_only' => true,
                    ],
                ]
            );
        }

        if (! is_null($this->database->redis_conf) && ! empty($this->database->redis_conf)) {
            $docker_compose['services'][$container_name]['volumes'][] = [
                'type' => 'bind',
                'source' => $this->configuration_dir.'/redis.conf',
                'target' => '/usr/local/etc/redis/redis.conf',
                'read_only' => true,
            ];
        }

        // Add custom docker run options
        $docker_run_options = convertDockerRunToCompose($this->database->custom_docker_run_options);
        $docker_compose = generateCustomDockerRunOptionsForDatabases($docker_run_options, $docker_compose, $container_name, $this->database->destination->network);

        if (! $this->database->isHealthcheckEnabled()) {
            unset($docker_compose['services'][$container_name]['healthcheck']);
        }
        $docker_compose = Yaml::dump($docker_compose, 10);
        $docker_compose_base64 = base64_encode($docker_compose);
        $this->commands[] = "echo '{$docker_compose_base64}' | base64 -d | tee $this->configuration_dir/docker-compose.yml > /dev/null";
        $readme = generate_readme_file($this->database->name, now());
        $this->commands[] = "echo '{$readme}' | tee $this->configuration_dir/README.md > /dev/null";
        $this->commands[] = 'echo '.escapeshellarg("Pulling {$database->image} image.");
        array_push($this->commands, ...$this->pullImageCommands("{$this->configuration_dir}/docker-compose.yml"));
        if ($this->database->enable_ssl) {
            $this->commands[] = "chown -R 999:999 $this->configuration_dir/ssl/server.key $this->configuration_dir/ssl/server.crt";
        }
        if (! is_null($this->database->redis_conf) && ! empty($this->database->redis_conf)) {
            $this->commands[] = "chown 999:999 $this->configuration_dir/redis.conf";
        }
        $this->commands[] = dockerStopCommand(30, $container_name, $this->database->destination->server).' 2>/dev/null || true';
        $this->commands[] = "docker rm -f $container_name 2>/dev/null || true";
        $this->commands[] = "docker compose -f $this->configuration_dir/docker-compose.yml up -d";
        $this->commands[] = "echo 'Database started.'";

        return $this->executeDatabaseStartCommands($this->commands, $database, $activity);
    }

    private function generate_local_persistent_volumes()
    {
        $local_persistent_volumes = [];
        foreach ($this->database->persistentStorages as $persistentStorage) {
            if ($persistentStorage->host_path !== '' && $persistentStorage->host_path !== null) {
                $local_persistent_volumes[] = $persistentStorage->host_path.':'.$persistentStorage->mount_path;
            } else {
                $volume_name = $persistentStorage->name;
                $local_persistent_volumes[] = $volume_name.':'.$persistentStorage->mount_path;
            }
        }

        return $local_persistent_volumes;
    }

    private function generate_local_persistent_volumes_only_volume_names()
    {
        $local_persistent_volumes_names = [];
        foreach ($this->database->persistentStorages as $persistentStorage) {
            if ($persistentStorage->host_path) {
                continue;
            }
            $name = $persistentStorage->name;
            $local_persistent_volumes_names[$name] = $persistentStorage->dockerComposeVolumeDefinition();
        }

        return $local_persistent_volumes_names;
    }

    private function generate_environment_variables()
    {
        $environment_variables = collect();
        // The stored REDIS_PASSWORD value, unresolved: the v4.3.23 server password of legacy databases.
        $this->resolvedRedisPassword = (string) $this->database->redis_password;
        $passwordVariable = $this->database->serverPasswordEnvironmentVariable();

        foreach ($this->database->runtime_environment_variables as $env) {
            $usesSecretManager = $this->database->environmentVariableUsesSecretManager($env);

            if ($passwordVariable?->is($env)) {
                $rawValue = (string) $this->database->resolveSecretManagerEnvironmentVariableValue($env);

                if ($rawValue !== '') {
                    // Credentials below are placed directly in the compose file (command).
                    $this->resolvedRedisPassword = $this->database->formatComposeFileValue($env, $rawValue);
                    $this->redisPasswordFromSecretManager = $usesSecretManager;
                }
            }

            if ($env->is_shared) {
                $environment_variables->push($env->key.'='.$this->database->resolveSecretManagerEnvironmentVariable($env));

                if ($env->key === 'REDIS_USERNAME') {
                    $this->resolvedRedisUsername = $this->database->resolveSecretManagerEnvironmentVariableValue($env);
                }
            } else {
                if ($env->key === 'REDIS_USERNAME' && ! $usesSecretManager) {
                    $env->update(['value' => $this->database->redis_username]);
                }

                if ($env->key === 'REDIS_USERNAME') {
                    $this->resolvedRedisUsername = $this->database->resolveSecretManagerEnvironmentVariableValue($env);
                }

                $environment_variables->push($env->key.'='.$this->database->resolveSecretManagerEnvironmentVariable($env));
            }
        }

        $this->addCoolifyEnvironmentVariables($environment_variables);

        return $environment_variables->all();
    }

    private function buildStartCommand(): string
    {
        $redisPassword = $this->requirePassArgument();
        $hasRedisConf = ! is_null($this->database->redis_conf) && ! empty($this->database->redis_conf);
        $redisConfPath = '/usr/local/etc/redis/redis.conf';

        if ($hasRedisConf) {
            $hasRequirePass = DatabaseGeneralSettings::configurationSetsRequirePass($this->database->redis_conf);

            if ($hasRequirePass) {
                $command = "redis-server $redisConfPath";
            } else {
                $command = "redis-server $redisConfPath --requirepass {$redisPassword}";
            }
        } else {
            $command = "redis-server --requirepass {$redisPassword} --appendonly yes";
        }

        if ($this->database->enable_ssl) {
            $sslArgs = [
                '--tls-port 6380',
                '--tls-cert-file /etc/redis/certs/server.crt',
                '--tls-key-file /etc/redis/certs/server.key',
                '--tls-ca-cert-file /etc/redis/certs/coolify-ca.crt',
                '--tls-auth-clients optional',
            ];
        }

        if (! empty($sslArgs)) {
            $command .= ' '.implode(' ', $sslArgs);
        }

        return $command;
    }

    /**
     * The password argument of the start command. Docker Compose splits the command like a shell, so the
     * password is quoted. Databases created before this release keep their unquoted v4.3.23 argument when
     * quoting would change it (quotes, backslashes, whitespace, ; & | < >): Compose splits or cuts the old
     * command there, so quoting now would change the password or options and can lose data.
     */
    private function requirePassArgument(): string
    {
        $keepsUnquotedPassword = $this->database->legacy_password_quoting
            && ! $this->redisPasswordFromSecretManager
            && strpbrk($this->resolvedRedisPassword, "\\'\";&|<> \t\r\n") !== false;

        return $keepsUnquotedPassword ? $this->resolvedRedisPassword : escapeshellarg($this->resolvedRedisPassword);
    }

    /**
     * The healthcheck pings with the server password and requires PONG, because redis-cli exits 0 on
     * error replies (NOAUTH, LOADING). A custom redis.conf with its own requirepass has a password that
     * Coolify does not know, so that check only requires that the server replies.
     */
    private function healthCheckCommand(): array
    {
        $port = $this->database->healthCheckPortArguments($this->database->redis_conf);

        if (DatabaseGeneralSettings::configurationSetsRequirePass($this->database->redis_conf)) {
            return ['CMD', 'redis-cli', ...$port, 'ping'];
        }

        $exitOnError = preg_match('~(^|/)redis:([0-5]|6\.[01])\b~', (string) $this->database->image) === 1 ? [] : ['-e'];

        return ['CMD', 'redis-cli', ...$port, '-a', $this->resolvedRedisPassword, '--no-auth-warning', ...$exitOnError, 'ping'];
    }

    private function add_custom_redis()
    {
        if (is_null($this->database->redis_conf) || empty($this->database->redis_conf)) {
            return;
        }
        $filename = 'redis.conf';
        $content = $this->database->redis_conf;
        $content_base64 = base64_encode($content);
        $this->commands[] = "echo '{$content_base64}' | base64 -d | tee $this->configuration_dir/{$filename} > /dev/null";
    }
}
